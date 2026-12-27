// Package engine موتور آزمون است: ورود شرکت‌کننده با کد، برگه آزمون،
// ذخیره خودکار پاسخ، ارسال و تصحیح.
//
// قاعده امنیتی: کلید پاسخ هرگز به مرورگر فرستاده نمی‌شود. برگه آزمون فقط
// گزینه‌ها را می‌گیرد و تصحیح تنها روی سرور انجام می‌شود.
package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

// App وابستگی‌های موتور آزمون.
type App struct {
	DB       *db.DB
	Log      *slog.Logger
	R        *web.Renderer
	Secret   []byte
	BaseURL  string
	ClientIP func(*http.Request) string
}

// Exam اطلاعات عمومی آزمون برای صفحه ورود.
type Exam struct {
	ID           int64
	TenantID     int64
	Title        string
	Description  string
	Code         string
	Duration     int
	StartsAt     time.Time
	EndsAt       time.Time
	ServerNow    time.Time
	Status       string
	OneAttempt   bool
	ShowResult   bool
	Shuffle      bool
	AllowBack    bool
	MonitorMode  string
	MonitorLimit int
	AccessMode   string
	Questions    int
	Joined       int
}

// resolve آزمون را از کد عمومی پیدا می‌کند. این تنها مسیری است که بدون
// زمینه مستأجر آغاز می‌شود؛ جدول exam_public_index عمداً RLS ندارد
// (فقط نگاشت کد به شناسه) و بقیه خواندن زیر RLS انجام می‌شود.
func (a *App) accessLocked(ctx context.Context, e *Exam, identityHash []byte) (bool, error) {
	var locked bool
	err := a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT locked_until > now() FROM exam_access_throttle WHERE exam_id=$1 AND identity_hash=$2),false)`, e.ID, identityHash).Scan(&locked)
		return err
	})
	return locked, err
}

func (a *App) recordAccessFailure(ctx context.Context, e *Exam, identityHash []byte) error {
	return a.recordAccessFailureLimit(ctx, e, identityHash, 5)
}

func (a *App) recordAccessFailureLimit(ctx context.Context, e *Exam, identityHash []byte, limit int) error {
	return a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO exam_access_throttle(tenant_id,exam_id,identity_hash,failures,locked_until)
			VALUES($1,$2,$3,1,NULL)
			ON CONFLICT(exam_id,identity_hash) DO UPDATE SET
			  failures=CASE WHEN exam_access_throttle.locked_until <= now()
			                      OR exam_access_throttle.updated_at <= now()-interval '15 minutes'
			                THEN 1 ELSE exam_access_throttle.failures+1 END,
			  locked_until=CASE WHEN exam_access_throttle.locked_until <= now()
			                          OR exam_access_throttle.updated_at <= now()-interval '15 minutes'
			                    THEN NULL
			                    WHEN exam_access_throttle.failures+1 >= $4 THEN now()+interval '15 minutes'
			                    ELSE exam_access_throttle.locked_until END,
			  updated_at=now()`, e.TenantID, e.ID, identityHash, limit)
		return err
	})
}

func (a *App) clearAccessFailures(ctx context.Context, e *Exam, identityHash []byte) error {
	return a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM exam_access_throttle WHERE exam_id=$1 AND identity_hash=$2`, e.ID, identityHash)
		return err
	})
}

func (a *App) resolve(ctx context.Context, code string) (*Exam, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	var examID, tenantID int64
	var active bool
	err := a.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT exam_id, tenant_id, is_active FROM exam_public_index WHERE unique_code = $1`,
			code).Scan(&examID, &tenantID, &active)
	})
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}

	e := &Exam{ID: examID, TenantID: tenantID, Code: code}
	err = a.DB.InScope(ctx, db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *sql.Tx) error {
		var settings []byte
		if e := tx.QueryRowContext(ctx, `
			SELECT title, COALESCE(description,''), duration_minutes, starts_at, ends_at, clock_timestamp(),
			       status, settings,
			       (SELECT count(*) FROM questions q WHERE q.exam_id = x.id AND q.deleted_at IS NULL),
			       (SELECT count(*) FROM attempts a WHERE a.exam_id = x.id AND a.deleted_at IS NULL)
			  FROM exams x WHERE x.id = $1 AND x.tenant_id = $2 AND x.deleted_at IS NULL`,
			examID, tenantID).Scan(&e.Title, &e.Description, &e.Duration, &e.StartsAt,
			&e.EndsAt, &e.ServerNow, &e.Status, &settings, &e.Questions, &e.Joined); e != nil {
			return e
		}
		var st map[string]any
		_ = json.Unmarshal(settings, &st)
		e.MonitorMode, e.MonitorLimit = monitorSettings(settings)
		e.AllowBack = true
		if v, ok := st["allow_back"].(bool); ok {
			e.AllowBack = v
		}
		e.OneAttempt, _ = st["one_attempt_only"].(bool)
		e.AccessMode, _ = st["access_mode"].(string)
		if v, ok := st["show_result"].(bool); ok {
			e.ShowResult = v
		} else {
			e.ShowResult = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e, nil
}

// ---------------------------------------------------------------------
//  صفحه ورود به آزمون
// ---------------------------------------------------------------------

type joinData struct {
	AvailableMinutes int
	Shortened        bool
	Exam             *Exam
	Error            string
	Closed           bool
	NotStart         bool
	Name             string
	Ident            string
	Message          string
	AccessMode       string
}

// Join صفحه ورود شرکت‌کننده.
func (a *App) Join(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	ctx := r.Context()
	e, err := a.resolve(ctx, code)
	if err != nil {
		a.notFound(w, r)
		return
	}
	d := joinData{Exam: e, Message: r.URL.Query().Get("msg"), AccessMode: e.AccessMode}
	now := e.ServerNow
	if available := e.EndsAt.Sub(now); available > 0 && available < time.Duration(e.Duration)*time.Minute {
		d.Shortened = true
		d.AvailableMinutes = int((available + time.Minute - 1) / time.Minute)
	}
	switch {
	case e.Status != "published":
		d.Closed = true
		d.Error = "این آزمون هنوز منتشر نشده یا بسته شده است."
	case now.Before(e.StartsAt):
		d.NotStart = true
		d.Error = "زمان شروع آزمون فرا نرسیده است."
	case now.After(e.EndsAt):
		d.Closed = true
		d.Error = "زمان این آزمون به پایان رسیده است."
	}
	a.render(w, r, "exam_join", e.Title+" — OmegaForm", "ورود به آزمون", d)
}

var errRosterChanged = errors.New("roster changed during exam entry")
var errExamFull = errors.New("exam participant limit reached")
var errAttemptOnce = errors.New("participant already attempted exam")

// Compare historical raw identifiers as well as newly normalized ones. The
// normalization rules changed, but existing attempt rows must not be rewritten
// or lose their one-attempt-only protection.
func hasEquivalentAttempt(ctx context.Context, tx *sql.Tx, tenantID, examID int64, normalized string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT participant_identifier FROM attempts
		WHERE exam_id=$1 AND tenant_id=$2 AND one_attempt_only AND deleted_at IS NULL`, examID, tenantID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var oldIdentifier string
		if err := rows.Scan(&oldIdentifier); err != nil {
			return false, err
		}
		if normalizeIdent(oldIdentifier) == normalized {
			return true, nil
		}
	}
	return false, rows.Err()
}

// The exam lock is shared with group synchronization; recheck the exact
// credential after acquiring it and keep the lock until the attempt commits.
func lockAndValidateExamStart(ctx context.Context, tx *sql.Tx, e *Exam, ident, name, verifiedHash string) error {
	var mode, status string
	var active bool
	var settings []byte
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(settings->>'access_mode',''),status,starts_at<=clock_timestamp() AND ends_at>=clock_timestamp(),settings FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, e.ID, e.TenantID).Scan(&mode, &status, &active, &settings); err != nil {
		return err
	}
	if !active || status != "published" || mode != e.AccessMode {
		return errRosterChanged
	}
	// Missing shuffle settings retain the historical randomized behavior.
	var st struct {
		Shuffle   *bool `json:"shuffle"`
		AllowBack *bool `json:"allow_back"`
	}
	_ = json.Unmarshal(settings, &st)
	e.MonitorMode, e.MonitorLimit = monitorSettings(settings)
	e.Shuffle = st.Shuffle == nil || *st.Shuffle
	e.AllowBack = st.AllowBack == nil || *st.AllowBack
	if mode == "password" {
		var currentName, currentHash string
		if err := tx.QueryRowContext(ctx, `SELECT full_name,COALESCE(password_hash,'') FROM exam_roster WHERE exam_id=$1 AND tenant_id=$2 AND identifier=$3`, e.ID, e.TenantID, ident).Scan(&currentName, &currentHash); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errRosterChanged
			}
			return err
		}
		if currentHash != verifiedHash || currentName != name {
			return errRosterChanged
		}
	}
	return nil
}

// Start ساخت تلاش جدید و هدایت به برگه آزمون.
func (a *App) Start(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	ctx := r.Context()
	e, err := a.resolve(ctx, code)
	if err != nil {
		a.notFound(w, r)
		return
	}
	now := e.ServerNow
	if e.Status != "published" || now.Before(e.StartsAt) || now.After(e.EndsAt) {
		http.Redirect(w, r, "/e/"+code+"?msg=closed", http.StatusSeeOther)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	ident := strings.TrimSpace(r.FormValue("identifier"))
	rejoin := func(msg string) {
		if msg != "" {
			http.Redirect(w, r, "/e/"+code+"?msg="+msg, http.StatusSeeOther)
			return
		}
		a.render(w, r, "exam_join", e.Title+" — OmegaForm", "ورود به آزمون", joinData{
			Exam: e, Error: "نام و شناسه (کد ملی یا شماره دانشجویی) را کامل وارد کن.", Name: name, Ident: ident, AccessMode: e.AccessMode,
		})
	}
	if len([]rune(name)) < 2 || len(ident) < 3 {
		rejoin("")
		return
	}
	// Legacy exams have an empty access_mode and remain open. Once roster access
	// is selected, authorization is checked against the server-side roster only.
	verifiedPasswordHash := ""
	if e.AccessMode == "password" {
		clientIP := auth.ClientIP(r)
		if a.ClientIP != nil {
			clientIP = a.ClientIP(r)
		}
		identKey := strings.ToLower(strings.TrimSpace(ident))
		accessHash := sha256.Sum256([]byte(clientIP + "|" + identKey))
		ipHash := sha256.Sum256([]byte("ip|" + clientIP))
		locked, lockErr := a.accessLocked(ctx, e, accessHash[:])
		ipLocked, ipLockErr := a.accessLocked(ctx, e, ipHash[:])
		if lockErr != nil || ipLockErr != nil || locked || ipLocked {
			auth.DummyVerify(r.FormValue("password"))
			rejoin("denied")
			return
		}
		var registeredName, registeredIdent, passwordHash string
		lookupErr := a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT full_name, identifier, COALESCE(password_hash,'') FROM exam_roster WHERE exam_id=$1 AND tenant_id=$2 AND identifier=$3`, e.ID, e.TenantID, ident).Scan(&registeredName, &registeredIdent, &passwordHash)
		})
		if lookupErr != nil {
			auth.DummyVerify(r.FormValue("password"))
			_ = a.recordAccessFailureLimit(ctx, e, accessHash[:], 5)
			_ = a.recordAccessFailureLimit(ctx, e, ipHash[:], 25)
			rejoin("denied")
			return
		}
		if e.AccessMode == "password" && !auth.VerifyPassword(passwordHash, r.FormValue("password")) {
			_ = a.recordAccessFailureLimit(ctx, e, accessHash[:], 5)
			_ = a.recordAccessFailureLimit(ctx, e, ipHash[:], 25)
			rejoin("denied")
			return
		}
		_ = a.clearAccessFailures(ctx, e, accessHash[:])
		verifiedPasswordHash = passwordHash
		name, ident = registeredName, registeredIdent
	}

	token := randToken()
	tokenHash := sha256.Sum256([]byte(token))
	norm := normalizeIdent(ident)
	identHash := sha256.Sum256([]byte(auth.NormalizeMobile(ident) + "|" + norm))

	var attemptID int64
	var attemptExpiry time.Time
	err = a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		if err := lockAndValidateExamStart(ctx, tx, e, ident, name, verifiedPasswordHash); err != nil {
			return err
		}
		if e.OneAttempt {
			duplicate, err := hasEquivalentAttempt(ctx, tx, e.TenantID, e.ID, norm)
			if err != nil {
				return err
			}
			if duplicate {
				return errAttemptOnce
			}
		}
		// سهمیه شرکت‌کننده زیر قفل آزمون خوانده می‌شود تا درخواست‌های هم‌زمان از آن رد نشوند.
		var maxPart int
		if err := tx.QueryRowContext(ctx,
			`SELECT max_participants_per_exam FROM v_tenant_effective_plan WHERE tenant_id = $1`,
			e.TenantID).Scan(&maxPart); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if maxPart > 0 {
			var joined int
			if err := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM attempts WHERE exam_id = $1 AND tenant_id = $2 AND deleted_at IS NULL`,
				e.ID, e.TenantID).Scan(&joined); err != nil {
				return err
			}
			if joined >= maxPart {
				return errExamFull
			}
		}
		// ترتیب اولیه ثابت است؛ در صورت فعال بودن تنظیم، تصادفی می‌شود.
		qrows, err := tx.QueryContext(ctx, `
			SELECT id, options FROM questions
			 WHERE exam_id = $1 AND deleted_at IS NULL ORDER BY sort_order, id`, e.ID)
		if err != nil {
			return err
		}
		defer qrows.Close()
		var order []int64
		optOrder := map[string][]string{}
		for qrows.Next() {
			var qid int64
			var opts []byte
			if err := qrows.Scan(&qid, &opts); err != nil {
				return err
			}
			order = append(order, qid)
			var list []struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(opts, &list)
			ids := make([]string, 0, len(list))
			for _, o := range list {
				ids = append(ids, o.ID)
			}
			if e.Shuffle {
				shuffleStrings(ids)
			}
			optOrder[strconv.FormatInt(qid, 10)] = ids
		}
		if err := qrows.Err(); err != nil {
			return err
		}
		if len(order) == 0 {
			return errors.New("no questions")
		}
		if e.Shuffle {
			shuffleInt64(order)
		}

		orderJSON, _ := json.Marshal(order)
		optJSON, _ := json.Marshal(optOrder)

		// Compute start after acquiring the exam lock and preparing the sheet.
		var started, ends time.Time
		var duration int
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp(), ends_at, duration_minutes FROM exams WHERE id=$1 AND tenant_id=$2`, e.ID, e.TenantID).Scan(&started, &ends, &duration); err != nil {
			return err
		}
		if !started.Before(ends) {
			return errRosterChanged
		}
		attemptExpiry = started.Add(time.Duration(duration) * time.Minute)
		if attemptExpiry.After(ends) {
			attemptExpiry = ends
		}

		ip := auth.ClientIP(r)
		if a.ClientIP != nil {
			ip = a.ClientIP(r)
		}
		return tx.QueryRowContext(ctx, `
			INSERT INTO attempts (exam_id, tenant_id, participant_name, participant_identifier,
			                      participant_identifier_norm, participant_identifier_hash,
			                      session_token_hash, question_order, option_order,
			                      one_attempt_only, started_at, expires_at, ip, user_agent, status, allow_back,monitor_mode,monitor_limit)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10,$11,$12,$13,$14,'in_progress',$15,$16,$17)
			RETURNING id`,
			e.ID, e.TenantID, name, ident, norm, identHash[:], tokenHash[:],
			string(orderJSON), string(optJSON), e.OneAttempt, started, attemptExpiry,
			nullIP(ip), truncate(r.UserAgent(), 300), e.AllowBack, e.MonitorMode, e.MonitorLimit).Scan(&attemptID)
	})
	if err != nil {
		if errors.Is(err, errRosterChanged) {
			rejoin("denied")
			return
		}
		if errors.Is(err, errExamFull) {
			rejoin("full")
			return
		}
		if errors.Is(err, errAttemptOnce) {
			rejoin("once")
			return
		}
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == "uq_attempts_single" {
			rejoin("once")
			return
		}
		if errors.Is(err, sql.ErrNoRows) || err.Error() == "no questions" {
			rejoin("empty")
			return
		}
		a.Log.Error("Failed to create attempt", "err", err, "exam", e.ID)
		rejoin("err")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     attemptCookie(code),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.secure(r),
		Expires:  attemptExpiry.Add(24 * time.Hour),
	})
	a.expireLegacyAttemptCookie(w, r, code)
	http.Redirect(w, r, "/e/"+code+"/take", http.StatusSeeOther)
}

func (a *App) secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// ---------------------------------------------------------------------
//  برگه آزمون
// ---------------------------------------------------------------------

// Take صفحه برگه آزمون (پوسته؛ داده با JSON می‌آید).
func (a *App) Take(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		http.Redirect(w, r, "/e/"+code+"?msg=expired", http.StatusSeeOther)
		return
	}
	a.render(w, r, "exam_take", e.Title+" — آزمون", "برگه آزمون", map[string]any{
		"Code": code, "Title": e.Title, "Name": att.Name,
	})
}

type optionOut struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type questionOut struct {
	ID               int64       `json:"id"`
	Index            int         `json:"index"`
	Type             string      `json:"type"`
	Body             string      `json:"body"`
	ImageURL         string      `json:"image_url,omitempty"`
	ImageDescription *string     `json:"image_description"`
	Score            float64     `json:"score"`
	Options          []optionOut `json:"options"`
	Selected         []string    `json:"selected"`
	Text             string      `json:"text"`
}

// State برگه آزمون را به‌صورت JSON می‌دهد. بدون کلید پاسخ.
func (a *App) State(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		writeJSON(w, 401, map[string]any{"error": "expired"})
		return
	}
	ctx := r.Context()

	type out struct {
		Title             string        `json:"title"`
		Status            string        `json:"status"`
		Remaining         int           `json:"remaining"`
		Clock             clockSnapshot `json:"clock"`
		LastSeq           int64         `json:"last_seq"`
		Total             int           `json:"total"`
		AllowBack         bool          `json:"allow_back"`
		Position          int           `json:"position"`
		AttemptID         int64         `json:"attempt_id"`
		MonitorMode       string        `json:"monitor_mode"`
		MonitorLimit      int           `json:"monitor_limit"`
		ExitCount         int           `json:"exit_count"`
		TerminationReason string        `json:"termination_reason"`
		Questions         []questionOut `json:"questions"`
	}
	res := out{Title: e.Title, Status: att.Status, Total: len(att.Order), AllowBack: att.AllowBack, Position: att.Position, AttemptID: att.ID, MonitorMode: att.MonitorMode, MonitorLimit: att.MonitorLimit, ExitCount: att.ExitCount, TerminationReason: att.TerminationReason}

	err = a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		// ترتیب سوال‌ها از تلاش خوانده می‌شود
		rows, e2 := tx.QueryContext(ctx, `
			SELECT id, type, body_html_clean, COALESCE(image_file_id::text,''), image_description, score, options, answer_key IS NOT NULL
			  FROM questions WHERE exam_id = $1 AND deleted_at IS NULL`, e.ID)
		if e2 != nil {
			return e2
		}
		defer rows.Close()
		byID := map[int64]questionOut{}
		for rows.Next() {
			var q questionOut
			var imageID string
			var opts []byte
			var hasKey bool
			if e3 := rows.Scan(&q.ID, &q.Type, &q.Body, &imageID, &q.ImageDescription, &q.Score, &opts, &hasKey); e3 != nil {
				return e3
			}
			var list []optionOut
			_ = json.Unmarshal(opts, &list)
			if imageID != "" {
				q.ImageURL = "/media/" + imageID + "?code=" + e.Code
			}
			// ترتیب گزینه‌ها per-attempt
			ordered := make([]optionOut, 0, len(list))
			byOpt := map[string]optionOut{}
			for _, o := range list {
				byOpt[o.ID] = o
			}
			if ids, ok := att.OptionOrder[strconv.FormatInt(q.ID, 10)]; ok {
				for _, id := range ids {
					if o, ok := byOpt[id]; ok {
						ordered = append(ordered, o)
					}
				}
			}
			if len(ordered) != len(list) {
				ordered = list
			}
			q.Options = ordered
			q.Selected = []string{}
			byID[q.ID] = q
		}

		// پاسخ‌های ذخیره‌شده
		arows, e2 := tx.QueryContext(ctx, `
			SELECT question_id, selected_options, COALESCE(descriptive_text,''), client_seq
			  FROM attempt_answers WHERE attempt_id = $1`, att.ID)
		if e2 != nil {
			return e2
		}
		defer arows.Close()
		answers := map[int64]struct {
			Sel  []string
			Text string
		}{}
		for arows.Next() {
			var qid int64
			var sel []byte
			var txt string
			var lastSeq int64
			if e3 := arows.Scan(&qid, &sel, &txt, &lastSeq); e3 != nil {
				return e3
			}
			if lastSeq > res.LastSeq {
				res.LastSeq = lastSeq
			}
			var s []string
			_ = json.Unmarshal(sel, &s)
			answers[qid] = struct {
				Sel  []string
				Text string
			}{Sel: s, Text: txt}
		}

		for i, qid := range att.Order {
			q, ok := byID[qid]
			if !ok {
				continue
			}
			q.Index = i + 1
			if ans, ok := answers[qid]; ok {
				q.Selected = ans.Sel
				q.Text = ans.Text
			}
			res.Questions = append(res.Questions, q)
		}
		return nil
	})
	if err != nil {
		a.Log.Error("Failed to read exam sheet", "err", err)
		writeJSON(w, 500, map[string]any{"error": "server"})
		return
	}

	current, err := a.finalize(ctx, e, att.ID, false)
	if err != nil {
		a.Log.Error("Failed to finalize expired attempt", "err", err)
		writeJSON(w, 500, map[string]any{"error": "server"})
		return
	}
	res.Clock, res.Status = current, current.Status
	if d := current.Deadline.Sub(current.ServerNow); d > 0 {
		res.Remaining = int((d + time.Second - 1) / time.Second)
	}
	a.refreshAttemptCookie(w, r, code, current.Deadline)
	writeJSON(w, 200, res)
}

type answerIn struct {
	QuestionID int64    `json:"q"`
	Options    []string `json:"options"`
	Text       string   `json:"text"`
	Seq        int64    `json:"seq"`
}

var errAttemptClosed = errors.New("attempt closed")
var errAttemptExpired = errors.New("attempt expired")

// Answer ذخیره خودکار یک پاسخ (idempotent با client_seq).
func (a *App) Answer(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		writeJSON(w, 401, map[string]any{"error": "expired"})
		return
	}

	ctx := r.Context()
	var in answerIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]any{"error": "bad_json"})
		return
	}
	sel, _ := json.Marshal(normalizeSel(in.Options))

	var affected int64
	err = a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		current, err := lockAttemptClock(ctx, tx, e.TenantID, e.ID, att.ID)
		if err != nil {
			return err
		}
		if current.Phase == "finished" {
			return errAttemptClosed
		}
		if current.Phase == "due" {
			return errAttemptExpired
		}
		var allowBack bool
		var position int
		if err := tx.QueryRowContext(ctx, `SELECT allow_back,current_position FROM attempts WHERE id=$1`, att.ID).Scan(&allowBack, &position); err != nil {
			return err
		}
		idx := -1
		for i, id := range att.Order {
			if id == in.QuestionID {
				idx = i
				break
			}
		}
		if idx < 0 || (!allowBack && idx != position) {
			return errNavigationConflict
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO attempt_answers (exam_id, attempt_id, tenant_id, question_id,
			                             selected_options, descriptive_text, client_seq, updated_at)
			VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7, now())
			ON CONFLICT (exam_id, attempt_id, question_id) DO UPDATE
			   SET selected_options = EXCLUDED.selected_options,
			       descriptive_text = EXCLUDED.descriptive_text,
			       client_seq       = EXCLUDED.client_seq,
			       updated_at       = now()
			 WHERE attempt_answers.client_seq < EXCLUDED.client_seq`,
			e.ID, att.ID, e.TenantID, in.QuestionID, string(sel), in.Text, in.Seq)
		if err != nil {
			return err
		}
		affected, err = res.RowsAffected()
		return err
	})
	if errors.Is(err, errNavigationConflict) {
		writeJSON(w, 409, map[string]any{"error": "navigation_conflict"})
		return
	}
	if errors.Is(err, errAttemptClosed) {
		writeJSON(w, 409, map[string]any{"error": "closed"})
		return
	}
	if errors.Is(err, errAttemptExpired) {
		writeJSON(w, 409, map[string]any{"error": "expired"})
		return
	}
	if err != nil {
		a.Log.Error("Failed to save answer", "err", err)
		writeJSON(w, 500, map[string]any{"error": "server"})
		return
	}
	if affected == 0 {
		// پاسخ کهنه (client_seq قدیمی‌تر) — بی‌صدا پذیرفته می‌شود
		writeJSON(w, 200, map[string]any{"ok": true, "stale": true})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// Submit ارسال نهایی.
func (a *App) Submit(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		writeJSON(w, 401, map[string]any{"error": "expired"})
		return
	}
	current, err := a.finalize(r.Context(), e, att.ID, true)
	if err != nil {
		a.Log.Error("Failed to grade attempt", "err", err)
		writeJSON(w, 500, map[string]any{"error": "server"})
		return
	}
	if current.Phase == "grace" {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "pending": true, "clock": current})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "redirect": "/e/" + code + "/done"})
}

// ---------------------------------------------------------------------
//  تصحیح
// ---------------------------------------------------------------------

type attemptInfo struct {
	ID                      int64
	Name                    string
	Status                  string
	ExpiresAt               time.Time
	Order                   []int64
	OptionOrder             map[string][]string
	Score                   float64
	Submitted               bool
	AllowBack               bool
	Position                int
	MonitorMode             string
	MonitorLimit, ExitCount int
	TerminationReason       string
}

func (a *App) currentAttempt(r *http.Request, code string) (*Exam, *attemptInfo, error) {
	e, err := a.resolve(r.Context(), code)
	if err != nil {
		return nil, nil, err
	}
	c, err := r.Cookie(attemptCookie(code))
	if err != nil || c.Value == "" {
		return nil, nil, errors.New("no attempt cookie")
	}
	h := sha256.Sum256([]byte(c.Value))
	att := &attemptInfo{OptionOrder: map[string][]string{}}
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		var orderJSON, optJSON []byte
		var submitted sql.NullTime
		err := tx.QueryRowContext(ctx, `
			SELECT id, participant_name, status, expires_at, question_order, option_order,
			       COALESCE(score,0), submitted_at, allow_back, current_position,monitor_mode,monitor_limit,tab_switch_count,COALESCE(termination_reason,'')
			  FROM attempts WHERE session_token_hash = $1 AND exam_id = $2 AND deleted_at IS NULL`,
			h[:], e.ID).Scan(&att.ID, &att.Name, &att.Status, &att.ExpiresAt,
			&orderJSON, &optJSON, &att.Score, &submitted, &att.AllowBack, &att.Position, &att.MonitorMode, &att.MonitorLimit, &att.ExitCount, &att.TerminationReason)
		if err != nil {
			return err
		}
		att.Submitted = submitted.Valid
		_ = json.Unmarshal(orderJSON, &att.Order)
		_ = json.Unmarshal(optJSON, &att.OptionOrder)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return e, att, nil
}

type answerKeyEntry struct {
	Correct bool    `json:"correct"`
	Weight  float64 `json:"weight"`
}

// grade تصحیح می‌کند و وضعیت را تنظیم می‌کند.
func (a *App) gradeTx(ctx context.Context, tx *sql.Tx, e *Exam, attemptID int64) error {
	var examNegative float64
	var policy string
	if err := tx.QueryRowContext(ctx,
		`SELECT negative_marking_ratio, multi_choice_policy FROM exams WHERE id = $1`,
		e.ID).Scan(&examNegative, &policy); err != nil {
		return err
	}

	// قفل ردیف تا دو درخواست هم‌زمان تصحیح نکنند
	var status string
	if err := tx.QueryRowContext(ctx,
		`SELECT status FROM attempts WHERE id = $1 FOR UPDATE`, attemptID).Scan(&status); err != nil {
		return err
	}
	if status != "in_progress" && status != "submitted" {
		return nil
	}

	rows, err := tx.QueryContext(ctx, `
			SELECT q.id, q.type, q.score, q.negative_ratio, q.answer_key
			  FROM questions q WHERE q.exam_id = $1 AND q.deleted_at IS NULL`, e.ID)
	if err != nil {
		return err
	}
	defer rows.Close()

	type qinfo struct {
		Type  string
		Score float64
		Neg   sql.NullFloat64
		Key   map[string]answerKeyEntry
	}
	qs := map[int64]qinfo{}
	for rows.Next() {
		var id int64
		var qi qinfo
		var keyJSON []byte
		if err := rows.Scan(&id, &qi.Type, &qi.Score, &qi.Neg, &keyJSON); err != nil {
			return err
		}
		_ = json.Unmarshal(keyJSON, &qi.Key)
		qs[id] = qi
	}

	arows, err := tx.QueryContext(ctx, `
			SELECT question_id, selected_options, COALESCE(descriptive_text,'')
			  FROM attempt_answers WHERE attempt_id = $1`, attemptID)
	if err != nil {
		return err
	}
	type ainfo struct {
		Sel  []string
		Text string
	}
	answers := map[int64]ainfo{}
	for arows.Next() {
		var qid int64
		var sel []byte
		var txt string
		if err := arows.Scan(&qid, &sel, &txt); err != nil {
			arows.Close()
			return err
		}
		var s []string
		_ = json.Unmarshal(sel, &s)
		answers[qid] = ainfo{Sel: s, Text: txt}
	}
	arows.Close()

	total := 0.0
	needsManual := false
	for qid, qi := range qs {
		ans, answered := answers[qid]
		if qi.Type == "descriptive" {
			if !answered || strings.TrimSpace(ans.Text) == "" {
				continue
			}
			needsManual = true
			if _, err := tx.ExecContext(ctx, `
					UPDATE attempt_answers SET is_correct = NULL
					 WHERE attempt_id = $1 AND question_id = $2`, attemptID, qid); err != nil {
				return err
			}
			continue
		}
		if !answered {
			continue
		}
		correctIDs := map[string]bool{}
		for id, entry := range qi.Key {
			if entry.Correct {
				correctIDs[id] = true
			}
		}
		selIDs := map[string]bool{}
		for _, s := range ans.Sel {
			selIDs[s] = true
		}

		allRight := len(correctIDs) > 0 && len(correctIDs) == len(selIDs)
		if allRight {
			for id := range correctIDs {
				if !selIDs[id] {
					allRight = false
					break
				}
			}
		}
		hasWrong := false
		for id := range selIDs {
			if !correctIDs[id] {
				hasWrong = true
				break
			}
		}

		var earned float64
		var correct bool
		switch {
		case len(correctIDs) == 0:
			// کلید پاسخ خالی است؛ نمره‌ای داده یا کم نمی‌شود.
			earned, correct = 0, false
		case allRight && !hasWrong:
			earned, correct = qi.Score, true
		case qi.Type == "multi_choice" && policy == "partial" && !hasWrong && len(selIDs) > 0:
			// نمره جزئی: نسبت گزینه‌های درست انتخاب‌شده
			earned = qi.Score * float64(len(selIDs)) / float64(len(correctIDs))
			correct = false
		case hasWrong:
			neg := examNegative
			if qi.Neg.Valid {
				neg = qi.Neg.Float64
			}
			earned = -qi.Score * neg
			correct = false
		case len(selIDs) == 0:
			earned, correct = 0, false
		default:
			earned, correct = 0, false
		}

		total += earned
		if _, err := tx.ExecContext(ctx, `
				UPDATE attempt_answers SET is_correct = $3, earned_score = $4
				 WHERE attempt_id = $1 AND question_id = $2`, attemptID, qid, correct, earned); err != nil {
			return err
		}
	}

	if total < 0 {
		total = 0
	}
	newStatus := "graded"
	if needsManual {
		newStatus = "pending_manual"
	}
	_, err = tx.ExecContext(ctx, `
			UPDATE attempts
			   SET status = $2, score = $3, submitted_at = COALESCE(submitted_at, now()),
			       graded_at = CASE WHEN $2 = 'graded' THEN now() ELSE graded_at END
			 WHERE id = $1`, attemptID, newStatus, total)
	return err
}

// ---------------------------------------------------------------------
//  پایان
// ---------------------------------------------------------------------

type doneData struct {
	Exam      *Exam
	Attempt   *attemptInfo
	ShowScore bool
	Percent   int
}

// Done صفحه پایان آزمون.
func (a *App) Done(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		http.Redirect(w, r, "/e/"+code, http.StatusSeeOther)
		return
	}
	if att.Status == "in_progress" {
		current, err := a.finalize(r.Context(), e, att.ID, false)
		if err != nil {
			a.Log.Error("Failed to finalize attempt", "err", err)
			http.Error(w, "ثبت نتیجه ناموفق بود؛ دوباره تلاش کنید.", 500)
			return
		}
		if current.Phase != "finished" {
			http.Redirect(w, r, "/e/"+code+"/take", http.StatusSeeOther)
			return
		}
		if e2, a2, err := a.currentAttempt(r, code); err == nil {
			e, att = e2, a2
		} else {
			http.Error(w, "خواندن نتیجه ناموفق بود.", 500)
			return
		}
	}
	d := doneData{Exam: e, Attempt: att, ShowScore: e.ShowResult && att.Status == "graded"}
	if d.ShowScore {
		var maxScore float64
		_ = a.DB.InScope(r.Context(), db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx,
				`SELECT COALESCE(SUM(score),0) FROM questions WHERE exam_id = $1 AND deleted_at IS NULL`,
				e.ID).Scan(&maxScore)
		})
		if maxScore > 0 {
			d.Percent = int(att.Score / maxScore * 100)
			if d.Percent < 0 {
				d.Percent = 0
			}
		}
	}
	a.render(w, r, "exam_done", e.Title+" — پایان آزمون", "نتیجه آزمون", d)
}

// ---------------------------------------------------------------------
//  کمکی
// ---------------------------------------------------------------------

func (a *App) render(w http.ResponseWriter, r *http.Request, page, title, desc string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var b strings.Builder
	if err := a.R.RenderLayout(&b, "layout", page, web.Page{
		Theme: web.ThemeFor(r),
		Title: title, Desc: desc, Path: r.URL.Path,
		User: auth.From(r.Context()), CSRF: auth.CSRFFor(r), Data: data,
	}); err != nil {
		a.Log.Error("Failed to render page", "page", page, "err", err)
		http.Error(w, "خطای داخلی سرور", 500)
		return
	}
	_, _ = w.Write([]byte(b.String()))
}

// notFound صفحه «آزمون یافت نشد» را با همان قالب و تم بقیه سایت می‌نویسد.
// پیش‌تر HTML دست‌ساز بدون تم و بدون دکمه بازگشت بود.
func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	d := web.ErrorData{
		Code:    http.StatusNotFound,
		Title:   "آزمون یافت نشد",
		Message: "کد آزمون را دوباره بررسی کن؛ شاید لینک ناقص کپی شده باشد.",
	}
	var b strings.Builder
	if err := a.R.RenderLayout(&b, "layout", "error", web.Page{
		Theme: web.ThemeFor(r),
		Title: "آزمون یافت نشد — OmegaForm",
		Desc:  d.Title,
		Path:  r.URL.Path,
		User:  auth.From(r.Context()),
		CSRF:  auth.CSRFFor(r),
		Data:  d,
	}); err != nil || b.Len() == 0 {
		if err != nil {
			a.Log.Error("Failed to render exam 404 page", "err", err)
		}
		http.Error(w, d.Message, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(b.String()))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func attemptCookie(code string) string { return "of_att_" + strings.ToLower(code) }

func normalizeIdent(s string) string { return auth.NormalizeExamIdentifier(s) }

func normalizeSel(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] || len(out) >= 12 {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if out == nil {
		out = []string{}
	}
	// مرتب‌سازی برای مقایسه یکتا و پایدار
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func randToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func shuffleStrings(s []string) {
	for i := len(s) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return
		}
		j := int(n.Int64())
		s[i], s[j] = s[j], s[i]
	}
}

func shuffleInt64(s []int64) {
	for i := len(s) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return
		}
		j := int(n.Int64())
		s[i], s[j] = s[j], s[i]
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func nullIP(ip string) any {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return nil
	}
	return parsed.String()
}
