package panel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/jalali"
)

const tehranZone = "Asia/Tehran"

func tehran() *time.Location {
	if l, err := time.LoadLocation(tehranZone); err == nil {
		return l
	}
	return time.FixedZone("+0330", 3*3600+30*60)
}

// parseLocal ورودی datetime-local را به وقت UTC تبدیل می‌کند.
func parseLocal(s string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02T15:04", s, tehran())
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// fmtLocal نمایش تاریخ و ساعت برای کاربر، به شمسی و وقت تهران.
func fmtLocal(t time.Time) string {
	lt := t.In(tehran())
	if lt.IsZero() {
		return "—"
	}
	y, m, d := jalali.FromGregorian(lt)
	return jalali.Format(y, m, d) + " · " + jalali.Clock(lt.Hour(), lt.Minute())
}

func fmtLocalInput(t time.Time) string { return t.In(tehran()).Format("2006-01-02T15:04") }

// fmtJalaliDate تاریخ شمسی برای مقدار پیش‌فرض فیلد متنی (۱۴۰۴/۰۹/۱۲).
func fmtJalaliDate(t time.Time) string {
	y, m, d := jalali.FromGregorian(t.In(tehran()))
	return jalali.Format(y, m, d)
}

// fmtJalaliClock ساعت را با ارقام فارسی برمی‌گرداند (۰۹:۳۰).
func fmtJalaliClock(t time.Time) string {
	lt := t.In(tehran())
	return jalali.Clock(lt.Hour(), lt.Minute())
}

// parseWhen تاریخ شمسی + ساعت را به زمان UTC تبدیل می‌کند. اگر فیلدهای تازه خالی
// باشند، مقدار قدیمی datetime-local خوانده می‌شود تا لینک‌های قبلی نشکنند.
func parseWhen(dateStr, clockStr, legacy string) (time.Time, error) {
	dateStr = strings.TrimSpace(dateStr)
	clockStr = strings.TrimSpace(clockStr)
	if dateStr == "" && clockStr == "" && legacy != "" {
		return parseLocal(legacy)
	}
	if dateStr == "" {
		return time.Time{}, jalali.ErrInvalid
	}
	jy, jm, jd, err := jalali.Parse(dateStr)
	if err != nil {
		return time.Time{}, err
	}
	h, mi := 0, 0
	if clockStr != "" {
		h, mi, err = jalali.ParseClock(clockStr)
		if err != nil {
			return time.Time{}, err
		}
	}
	g, err := jalali.ToGregorian(jy, jm, jd)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(g.Year(), g.Month(), g.Day(), h, mi, 0, 0, tehran()).UTC(), nil
}

// ---------------------------------------------------------------------
//  میزکار
// ---------------------------------------------------------------------

type dashData struct {
	ExamsTotal     int
	ExamsPublished int
	AttemptsTotal  int
	Attempts24h    int
	PendingGrading int
	ActiveExams    int
	MaxActiveExams int
	StorageMB      int
	MaxStorageMB   int
	Recent         []ExamRow
	Limits         Limits
	CanCreate      bool
}

// Dashboard میزکار مشتری.
func (a *App) Dashboard(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	d := dashData{Limits: Limits{}, CanCreate: true}
	ctx := r.Context()
	lim, err := a.LimitsOf(ctx, u.TenantID)
	if err != nil {
		a.Log.Error("خواندن پلن ناموفق", "err", err)
		a.fail(w, 500, "خواندن اطلاعات پلن ناموفق بود.")
		return
	}
	d.Limits = lim
	d.MaxActiveExams = lim.MaxActiveExams
	d.MaxStorageMB = lim.MaxStorageMB
	d.CanCreate = lim.CanWrite() && u != nil && u.CanOperate()

	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_ = tx.QueryRowContext(ctx, `
			SELECT count(*),
			       count(*) FILTER (WHERE status = 'published'),
			       count(*) FILTER (WHERE status = 'published' AND deleted_at IS NULL)
			  FROM exams WHERE tenant_id = $1 AND deleted_at IS NULL`, u.TenantID).
			Scan(&d.ExamsTotal, &d.ExamsPublished, &d.ActiveExams)
		_ = tx.QueryRowContext(ctx,
			`SELECT count(*), count(*) FILTER (WHERE created_at > now() - interval '24 hours')
			   FROM attempts WHERE tenant_id = $1 AND deleted_at IS NULL`, u.TenantID).
			Scan(&d.AttemptsTotal, &d.Attempts24h)
		_ = tx.QueryRowContext(ctx,
			`SELECT count(*) FROM attempts WHERE tenant_id = $1 AND status = 'pending_manual'`,
			u.TenantID).Scan(&d.PendingGrading)
		d.Recent = queryExams(ctx, tx, u.TenantID, 5)
		return nil
	})

	a.render(w, r, "panel", "dashboard",
		"میزکار — OmegaForm",
		"نمای کلی آزمون‌ها، شرکت‌کنندگان و مصرف پلن.",
		d)
}

// ---------------------------------------------------------------------
//  فهرست آزمون‌ها
// ---------------------------------------------------------------------

type examsData struct {
	Exams     []ExamRow
	Limits    Limits
	CanCreate bool
	Filter    string
}

// Exams فهرست آزمون‌ها.
func (a *App) Exams(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	d := examsData{Limits: lim, Filter: r.URL.Query().Get("status")}
	d.CanCreate = lim.CanWrite() && u != nil && u.CanOperate()
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		d.Exams = queryExams(ctx, tx, u.TenantID, 100)
		return nil
	})
	a.render(w, r, "panel", "exams", "آزمون‌ها — OmegaForm",
		"ساخت و مدیریت آزمون‌های آنلاین.", d)
}

func queryExams(ctx context.Context, tx *sql.Tx, tenantID int64, limit int) []ExamRow {
	rows, err := tx.QueryContext(ctx, `
		SELECT e.id, e.title, e.unique_code, e.status, e.duration_minutes,
		       e.starts_at, e.ends_at, e.created_at,
		       (SELECT count(*) FROM questions q WHERE q.exam_id = e.id AND q.deleted_at IS NULL),
		       (SELECT count(*) FROM attempts  a WHERE a.exam_id = e.id AND a.deleted_at IS NULL)
		  FROM exams e
		 WHERE e.tenant_id = $1 AND e.deleted_at IS NULL
		 ORDER BY e.created_at DESC
		 LIMIT $2`, tenantID, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []ExamRow
	for rows.Next() {
		var e ExamRow
		var starts, ends, created time.Time
		if err := rows.Scan(&e.ID, &e.Title, &e.Code, &e.Status, &e.Duration,
			&starts, &ends, &created, &e.Questions, &e.Attempts); err != nil {
			return out
		}
		e.StartsAt, e.EndsAt, e.CreatedAt = fmtLocal(starts), fmtLocal(ends), fmtLocal(created)
		out = append(out, e)
	}
	return out
}

// ---------------------------------------------------------------------
//  ساخت آزمون
// ---------------------------------------------------------------------

type newExamData struct {
	Limits   Limits
	Error    string
	Defaults map[string]string
}

// NewExamForm فرم ساخت آزمون.
func (a *App) NewExamForm(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "ساخت آزمون", u.CanOperate()) {
		return
	}
	lim, _ := a.LimitsOf(r.Context(), u.TenantID)
	if !lim.CanWrite() {
		a.fail(w, http.StatusForbidden, "پلن فعلی اجازه ساخت آزمون جدید نمی‌دهد.")
		return
	}
	now := time.Now()
	startAt := now.Add(24 * time.Hour)
	endAt := now.Add(48 * time.Hour)
	a.render(w, r, "panel", "exam_new", "آزمون جدید — OmegaForm",
		"ساخت آزمون آنلاین جدید.", newExamData{
			Limits: lim,
			Defaults: map[string]string{
				"starts_date": fmtJalaliDate(startAt),
				"starts_time": fmtJalaliClock(startAt),
				"ends_date":   fmtJalaliDate(endAt),
				"ends_time":   fmtJalaliClock(endAt),
			},
		})
}

// CreateExam ثبت آزمون جدید.
func (a *App) CreateExam(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "ساخت آزمون", u.CanOperate()) {
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	if !lim.CanWrite() {
		a.fail(w, http.StatusForbidden, "پلن فعلی اجازه ساخت آزمون جدید نمی‌دهد.")
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	desc := strings.TrimSpace(r.FormValue("description"))
	duration, _ := strconv.Atoi(r.FormValue("duration_minutes"))
	negStr := strings.TrimSpace(r.FormValue("negative_ratio"))
	// زمان شروع/پایان: تاریخ شمسی + ساعت، یا مقدار قدیمی starts_at
	startsDate := r.FormValue("starts_date")
	startsTime := r.FormValue("starts_time")
	endsDate := r.FormValue("ends_date")
	endsTime := r.FormValue("ends_time")
	startsLegacy := r.FormValue("starts_at")
	endsLegacy := r.FormValue("ends_at")

	fail := func(msg string) {
		a.render(w, r, "panel", "exam_new", "آزمون جدید — OmegaForm", "", newExamData{
			Limits: lim, Error: msg,
			Defaults: map[string]string{
				"starts_date": startsDate, "starts_time": startsTime,
				"ends_date": endsDate, "ends_time": endsTime,
				"title": title, "description": desc,
				"duration_minutes": r.FormValue("duration_minutes"),
				"negative_ratio":   negStr,
			},
		})
	}

	if len(title) < 3 || len(title) > 200 {
		fail("عنوان آزمون باید بین ۳ تا ۲۰۰ کاراکتر باشد.")
		return
	}
	if duration < 1 || duration > 600 {
		fail("مدت آزمون باید بین ۱ تا ۶۰۰ دقیقه باشد.")
		return
	}
	starts, err := parseWhen(startsDate, startsTime, startsLegacy)
	if err != nil {
		fail("تاریخ/ساعت شروع معتبر نیست (نمونه: ۱۴۰۴/۰۹/۱۲ و ۰۹:۳۰).")
		return
	}
	ends, err := parseWhen(endsDate, endsTime, endsLegacy)
	if err != nil {
		fail("تاریخ/ساعت پایان معتبر نیست (نمونه: ۱۴۰۴/۰۹/۱۲ و ۰۹:۳۰).")
		return
	}
	if !ends.After(starts) {
		fail("زمان پایان باید بعد از زمان شروع باشد.")
		return
	}
	neg := 0.0
	if negStr != "" {
		if v, e := strconv.ParseFloat(negStr, 64); e == nil && v >= 0 && v <= 1 {
			neg = v
		}
	}
	oneAttempt := r.FormValue("one_attempt_only") == "on"
	showResult := r.FormValue("show_result") != "off"
	shuffle := r.FormValue("shuffle") != "off"

	settings := fmt.Sprintf(`{"one_attempt_only":%t,"show_result":%t,"shuffle":%t,"require_password":false}`,
		oneAttempt, showResult, shuffle)

	var id int64
	err = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		code, e := uniqueCode(ctx, tx)
		if e != nil {
			return e
		}
		return tx.QueryRowContext(ctx, `
			INSERT INTO exams (tenant_id, unique_code, title, description, duration_minutes,
			                   starts_at, ends_at, negative_marking_ratio, settings, status, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,'draft',$10)
			RETURNING id`,
			u.TenantID, code, title, desc, duration, starts, ends, neg, settings, u.ID).Scan(&id)
	})
	if err != nil {
		a.Log.Error("ساخت آزمون ناموفق", "err", err)
		fail("ذخیره آزمون ناموفق بود: " + err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?ok=created", id), http.StatusSeeOther)
}

func uniqueCode(ctx context.Context, tx *sql.Tx) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	for i := 0; i < 12; i++ {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		var sb strings.Builder
		for _, x := range b {
			sb.WriteByte(alphabet[int(x)%len(alphabet)])
		}
		code := sb.String()
		var exists bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM exams WHERE unique_code = $1)`, code).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			return code, nil
		}
	}
	return "", errors.New("ساخت کد یکتا ناموفق بود")
}

// ---------------------------------------------------------------------
//  جزئیات آزمون
// ---------------------------------------------------------------------

type questionRow struct {
	ID      int64
	Type    string
	Body    string
	Score   float64
	Options int
}

func (q questionRow) TypeLabel() string {
	switch q.Type {
	case "single_choice":
		return "تک‌گزینه‌ای"
	case "multi_choice":
		return "چندگزینه‌ای"
	case "descriptive":
		return "تشریحی"
	}
	return q.Type
}

type examDetailData struct {
	Exam       ExamRow
	Desc       string
	Negative   float64
	OneAttempt bool
	Questions  []questionRow
	Limits     Limits
	PublicURL  string
	CanEdit    bool
	AvgScore   string
}

// ExamDetail صفحه یک آزمون.
func (a *App) ExamDetail(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	d := examDetailData{Limits: lim}
	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var starts, ends, created time.Time
		var settings []byte
		err := tx.QueryRowContext(ctx, `
			SELECT e.id, e.title, e.unique_code, e.status, e.duration_minutes,
			       e.starts_at, e.ends_at, e.created_at,
			       COALESCE(e.description,''), e.negative_marking_ratio, e.settings,
			       (SELECT count(*) FROM questions q WHERE q.exam_id = e.id AND q.deleted_at IS NULL),
			       (SELECT count(*) FROM attempts  a WHERE a.exam_id = e.id AND a.deleted_at IS NULL)
			  FROM exams e WHERE e.id = $1 AND e.tenant_id = $2 AND e.deleted_at IS NULL`,
			id, u.TenantID).Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status,
			&d.Exam.Duration, &starts, &ends, &created, &d.Desc, &d.Negative, &settings,
			&d.Exam.Questions, &d.Exam.Attempts)
		if err != nil {
			return err
		}
		d.Exam.StartsAt, d.Exam.EndsAt, d.Exam.CreatedAt = fmtLocal(starts), fmtLocal(ends), fmtLocal(created)
		d.OneAttempt = strings.Contains(string(settings), `"one_attempt_only":true`)

		rows, e := tx.QueryContext(ctx, `
			SELECT id, type, body_html_clean, score, COALESCE(jsonb_array_length(options),0)
			  FROM questions WHERE exam_id = $1 AND deleted_at IS NULL
			 ORDER BY sort_order`, id)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var q questionRow
			if e := rows.Scan(&q.ID, &q.Type, &q.Body, &q.Score, &q.Options); e != nil {
				return e
			}
			d.Questions = append(d.Questions, q)
		}
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	if err != nil {
		a.Log.Error("خواندن آزمون ناموفق", "err", err)
		a.fail(w, 500, "خواندن آزمون ناموفق بود.")
		return
	}
	d.PublicURL = a.PublicURL(d.Exam.Code)
	d.CanEdit = d.Exam.Status != "published" && lim.CanWrite()
	a.render(w, r, "panel", "exam_detail", d.Exam.Title+" — OmegaForm",
		"جزئیات آزمون، سوال‌ها و انتشار.", d)
}

// ---------------------------------------------------------------------
//  سوال جدید
// ---------------------------------------------------------------------

type newQuestionData struct {
	ExamID int64
	Exam   ExamRow
	Error  string
}

// NewQuestionForm فرم سوال جدید.
func (a *App) NewQuestionForm(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "افزودن سؤال", u.CanOperate()) {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	d := newQuestionData{ExamID: id}
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT id, title, unique_code, status FROM exams
			  WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`, id, u.TenantID).
			Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status)
	})
	if err != nil {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	if d.Exam.Status == "published" {
		a.fail(w, http.StatusConflict, "سوالات آزمون منتشرشده قفل است. ابتدا آزمون را ببند یا کپی کن.")
		return
	}
	a.render(w, r, "panel", "question_new", "سوال جدید — OmegaForm", "افزودن سوال به آزمون.", d)
}

// CreateQuestion ثبت سوال.
func (a *App) CreateQuestion(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "افزودن سؤال", u.CanOperate()) {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	qtype := r.FormValue("type")
	body := strings.TrimSpace(r.FormValue("body"))
	scoreStr := r.FormValue("score")
	if qtype != "single_choice" && qtype != "multi_choice" && qtype != "descriptive" {
		qtype = "single_choice"
	}
	d := newQuestionData{ExamID: id, Error: ""}
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT id, title, unique_code, status FROM exams
			WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`, id, u.TenantID).
			Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status)
	})
	fail := func(msg string) {
		d.Error = msg
		a.render(w, r, "panel", "question_new", "سوال جدید — OmegaForm", "", d)
	}
	if strings.TrimSpace(body) == "" {
		fail("متن سوال نمی‌تواند خالی باشد.")
		return
	}
	score, _ := strconv.ParseFloat(strings.ReplaceAll(scoreStr, "٫", "."), 64)
	if score <= 0 || score > 100 {
		score = 1
	}

	texts := r.Form["opt_text"]
	correct := map[string]bool{}
	for _, v := range r.Form["opt_correct"] {
		correct[v] = true
	}

	var options, answerKey string
	if qtype == "descriptive" {
		options = "[]"
		answerKey = "{}"
	} else {
		var opts []string // متن گزینه‌ها
		var keys []bool   // درست/غلط، هم‌راستا با opts
		for i, t := range texts {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			opts = append(opts, t)
			keys = append(keys, correct[strconv.Itoa(i)])
		}
		if len(opts) < 2 {
			fail("حداقل دو گزینه لازم است.")
			return
		}
		anyCorrect := false
		for _, k := range keys {
			if k {
				anyCorrect = true
			}
		}
		if !anyCorrect {
			fail("حداقل یک گزینه را به‌عنوان پاسخ درست علامت بزن.")
			return
		}

		var ob, kb strings.Builder
		ob.WriteString("[")
		kb.WriteString("{")
		for i, t := range opts {
			id := string(rune('a' + i))
			if i > 0 {
				ob.WriteString(",")
				kb.WriteString(",")
			}
			fmt.Fprintf(&ob, `{"id":%q,"text":%q}`, id, t)
			fmt.Fprintf(&kb, `%q:{"correct":%t,"weight":1}`, id, keys[i])
		}
		ob.WriteString("]")
		kb.WriteString("}")
		options, answerKey = ob.String(), kb.String()
	}

	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var order int
		if e := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(sort_order),0)+1 FROM questions WHERE exam_id = $1`, id).Scan(&order); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `
			INSERT INTO questions (exam_id, type, body_html, body_html_clean, options, answer_key,
			                       score, sort_order)
			VALUES ($1,$2,$3,$3,$4::jsonb,$5::jsonb,$6,$7)`,
			id, qtype, body, options, answerKey, score, order)
		return e
	})
	if err != nil {
		a.Log.Error("ثبت سوال ناموفق", "err", err)
		fail("ذخیره سوال ناموفق بود: " + err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?ok=created#questions", id), http.StatusSeeOther)
}

// ---------------------------------------------------------------------
//  عملیات آزمون
// ---------------------------------------------------------------------

// Publish آزمون را منتشر می‌کند (با بررسی سهمیه و شروع تریال).
func (a *App) Publish(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "انتشار آزمون", u.CanOperate()) {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, err := a.LimitsOf(ctx, u.TenantID)
	if err != nil {
		a.fail(w, 500, "خواندن پلن ناموفق بود.")
		return
	}
	if !lim.CanWrite() {
		a.fail(w, http.StatusForbidden, "وضعیت حساب اجازه انتشار آزمون نمی‌دهد.")
		return
	}

	var problems []string
	err = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var status string
		var questions int
		var starts, ends time.Time
		if e := tx.QueryRowContext(ctx, `
			SELECT status,
			       (SELECT count(*) FROM questions q WHERE q.exam_id = e.id AND q.deleted_at IS NULL),
			       starts_at, ends_at
			  FROM exams e WHERE e.id = $1 AND tenant_id = $2 AND deleted_at IS NULL`,
			id, u.TenantID).Scan(&status, &questions, &starts, &ends); e != nil {
			return e
		}
		if status != "draft" {
			problems = append(problems, "این آزمون قبلاً منتشر شده است.")
			return nil
		}
		if questions == 0 {
			problems = append(problems, "آزمون بدون سوال قابل انتشار نیست.")
		}
		now := time.Now().UTC()
		if ends.Before(now) {
			problems = append(problems, "زمان پایان آزمون گذشته است؛ تاریخ‌ها را اصلاح کن.")
		}
		if len(problems) > 0 {
			return nil
		}

		// سهمیه: «فعال هم‌زمان»
		var active int
		if e := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM exams WHERE tenant_id = $1 AND status = 'published' AND deleted_at IS NULL`,
			u.TenantID).Scan(&active); e != nil {
			return e
		}
		if lim.MaxActiveExams > 0 && active >= lim.MaxActiveExams {
			problems = append(problems, fmt.Sprintf(
				"سقف آزمون فعال پلن %s پر شده است (%d از %d). یک آزمون را ببند یا پلن را ارتقا بده.",
				lim.PlanCode, active, lim.MaxActiveExams))
			return nil
		}

		_, e := tx.ExecContext(ctx, `
			UPDATE exams SET status = 'published', published_at = now()
			 WHERE id = $1 AND tenant_id = $2`, id, u.TenantID)
		return e
	})
	if err != nil {
		a.Log.Error("انتشار ناموفق", "err", err)
		a.fail(w, 500, "انتشار آزمون ناموفق بود.")
		return
	}
	if len(problems) > 0 {
		a.fail(w, http.StatusUnprocessableEntity, strings.Join(problems, " "))
		return
	}

	a.logAudit(ctx, u, "exam.publish", "exam", id)
	a.startTrialIfPossible(ctx, u)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?ok=published", id), http.StatusSeeOther)
}

// startTrialIfPossible تریال ۱۴ روزه را در اولین انتشار فعال می‌کند.
// قاعده تجاری: هر شماره موبایل فقط یک بار، حتی اگر حساب حذف و بازساخته شود.
func (a *App) startTrialIfPossible(ctx context.Context, u *auth.User) {
	h := sha256.New()
	h.Write(a.Secret)
	h.Write([]byte{0})
	h.Write([]byte(u.Mobile))
	phoneHash := h.Sum(nil)

	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var kind string
		var used sql.NullTime
		if e := tx.QueryRowContext(ctx, `
			SELECT COALESCE(p.kind,'free'), t.trial_used_at
			  FROM tenants t LEFT JOIN plans p ON p.id = t.plan_id WHERE t.id = $1`,
			u.TenantID).Scan(&kind, &used); e != nil {
			return e
		}
		if kind != "free" || used.Valid {
			return nil // پلن پولی یا تریال قبلاً گرفته شده
		}

		// هر شماره فقط یک تریال: اگر درج نشد، یعنی قبلاً گرفته است.
		res, e := tx.ExecContext(ctx, `
			INSERT INTO trial_grants (phone_hash, first_tenant_id) VALUES ($1, $2)
			ON CONFLICT (phone_hash) DO NOTHING`, phoneHash, u.TenantID)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			a.Log.Info("تریاl تکراری رد شد", "tenant_id", u.TenantID)
			return nil
		}

		_, e = tx.ExecContext(ctx, `
			UPDATE tenants
			   SET plan_id      = (SELECT id FROM plans WHERE code = 'trial'),
			       trial_used_at = now(),
			       trial_ends_at = now() + ((SELECT trial_days FROM plans WHERE code = 'trial') || ' days')::interval
			 WHERE id = $1`, u.TenantID)
		return e
	})
}

// Close آزمون را می‌بندد.
func (a *App) Close(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx,
			`UPDATE exams SET status = 'closed' WHERE id = $1 AND tenant_id = $2`, id, u.TenantID)
		return e
	})
	a.logAudit(ctx, u, "exam.close", "exam", id)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?ok=closed", id), http.StatusSeeOther)
}

// DeleteExam حذف نرم.
func (a *App) DeleteExam(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx,
			`UPDATE exams SET deleted_at = now() WHERE id = $1 AND tenant_id = $2`, id, u.TenantID)
		return e
	})
	a.logAudit(ctx, u, "exam.delete", "exam", id)
	http.Redirect(w, r, "/app/exams?ok=deleted", http.StatusSeeOther)
}

// ---------------------------------------------------------------------
//  نتایج
// ---------------------------------------------------------------------

type resultRow struct {
	Name      string
	Score     string
	Status    string
	StartedAt string
	Submitted string
	TabSwitch int
}

type resultsData struct {
	Exam      ExamRow
	Rows      []resultRow
	Count     int
	Average   string
	Max       string
	Min       string
	Pending   int
	CanExport bool
}

// Results نتایج آزمون.
func (a *App) Results(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	d := resultsData{CanExport: lim.CanExport}
	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		if e := tx.QueryRowContext(ctx,
			`SELECT id, title, unique_code, status FROM exams
			  WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`, id, u.TenantID).
			Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status); e != nil {
			return e
		}
		rows, e := tx.QueryContext(ctx, `
			SELECT participant_name, COALESCE(score,0), status, started_at,
			       COALESCE(submitted_at, started_at), tab_switch_count
			  FROM attempts WHERE exam_id = $1 AND deleted_at IS NULL
			 ORDER BY created_at`, id)
		if e != nil {
			return e
		}
		defer rows.Close()
		var scores []float64
		for rows.Next() {
			var rr resultRow
			var sc float64
			var started, submitted time.Time
			if e := rows.Scan(&rr.Name, &sc, &rr.Status, &started, &submitted, &rr.TabSwitch); e != nil {
				return e
			}
			rr.Score = strconv.FormatFloat(sc, 'f', 2, 64)
			rr.StartedAt, rr.Submitted = fmtLocal(started), fmtLocal(submitted)
			switch rr.Status {
			case "pending_manual":
				d.Pending++
				rr.Status = "در انتظار تصحیح"
			case "graded", "auto_graded":
				rr.Status = "تصحیح‌شده"
				scores = append(scores, sc)
			case "in_progress":
				rr.Status = "در حال آزمون"
			case "submitted":
				rr.Status = "ارسال‌شده"
			case "voided":
				rr.Status = "باطل"
			}
			d.Rows = append(d.Rows, rr)
		}
		d.Count = len(d.Rows)
		if len(scores) > 0 {
			sum, mx, mn := 0.0, scores[0], scores[0]
			for _, s := range scores {
				sum += s
				if s > mx {
					mx = s
				}
				if s < mn {
					mn = s
				}
			}
			d.Average = strconv.FormatFloat(sum/float64(len(scores)), 'f', 2, 64)
			d.Max = strconv.FormatFloat(mx, 'f', 2, 64)
			d.Min = strconv.FormatFloat(mn, 'f', 2, 64)
		}
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	if err != nil {
		a.Log.Error("خواندن نتایج ناموفق", "err", err)
		a.fail(w, 500, "خواندن نتایج ناموفق بود.")
		return
	}
	a.render(w, r, "panel", "results", "نتایج "+d.Exam.Title+" — OmegaForm",
		"کارنامه و آمار آزمون.", d)
}

// ExportResults خروجی CSV.
func (a *App) ExportResults(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	if !lim.CanExport {
		a.fail(w, http.StatusForbidden, "خروجی گرفتن در پلن فعلی فعال نیست.")
		return
	}
	var rows [][]string
	rows = append(rows, []string{"name", "score", "status", "started_at", "submitted_at", "tab_switches"})
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		rs, e := tx.QueryContext(ctx, `
			SELECT participant_name, COALESCE(score,0), status, started_at,
			       COALESCE(submitted_at, started_at), tab_switch_count
			  FROM attempts WHERE exam_id = $1 AND deleted_at IS NULL ORDER BY created_at`, id)
		if e != nil {
			return e
		}
		defer rs.Close()
		for rs.Next() {
			var name, status string
			var sc float64
			var st, sub time.Time
			var tabs int
			if e := rs.Scan(&name, &sc, &status, &st, &sub, &tabs); e != nil {
				return e
			}
			rows = append(rows, []string{name, strconv.FormatFloat(sc, 'f', 2, 64), status,
				st.Format(time.RFC3339), sub.Format(time.RFC3339), strconv.Itoa(tabs)})
		}
		return nil
	})
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="exam-%d-results.csv"`, id))
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // BOM برای اکسل فارسی
	cw := csv.NewWriter(w)
	_ = cw.WriteAll(rows)
}

// ---------------------------------------------------------------------
//  صورتحساب
// ---------------------------------------------------------------------

type planRow struct {
	Code          string
	Title         string
	Kind          string
	Price         string
	ActiveExams   int
	Participants  int
	Storage       int
	CanExport     bool
	CanAnalytics  bool
	CanLive       bool
	CanWhiteLabel bool
	CanSMS        bool
	Current       bool
}

type billingData struct {
	Limits      Limits
	Plans       []planRow
	Active      int
	StorageMB   int
	Pending     string
	PlanTitle   string
	OpenRequest *openRequest
	Requests    []requestRow
	Done        string
}

// openRequest درخواست باز (در انتظار بررسی) است.
type openRequest struct {
	PlanCode  string
	PlanTitle string
	CreatedAt string
}

type requestRow struct {
	PlanTitle  string
	Status     string
	StatusText string
	CreatedAt  string
}

// Billing صفحه پلن و مصرف.
func (a *App) Billing(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "مدیریت اشتراک و صورت‌حساب", u.CanManageWorkspace()) {
		return
	}
	ctx := r.Context()
	lim, err := a.LimitsOf(ctx, u.TenantID)
	if err != nil {
		a.fail(w, 500, "خواندن پلن ناموفق بود.")
		return
	}
	d := billingData{Limits: lim, Pending: r.URL.Query().Get("ok"), Done: r.URL.Query().Get("done")}
	d.Active = a.CountActiveExams(ctx, u.TenantID)
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_ = tx.QueryRowContext(ctx,
			`SELECT COALESCE(SUM(size_bytes),0)/1048576 FROM files WHERE tenant_id = $1`,
			u.TenantID).Scan(&d.StorageMB)
		_ = tx.QueryRowContext(ctx, `SELECT title FROM plans WHERE code = $1`, lim.PlanCode).Scan(&d.PlanTitle)
		rows, e := tx.QueryContext(ctx, `
			SELECT code, title, kind, price_toman, max_active_exams, max_participants_per_exam,
			       max_storage_mb, can_export_results, can_see_analytics,
			       can_use_live_monitor, can_white_label, can_send_sms
			  FROM plans WHERE is_active AND is_public ORDER BY price_toman`)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var p planRow
			var price int64
			if e := rows.Scan(&p.Code, &p.Title, &p.Kind, &price, &p.ActiveExams,
				&p.Participants, &p.Storage, &p.CanExport, &p.CanAnalytics,
				&p.CanLive, &p.CanWhiteLabel, &p.CanSMS); e != nil {
				return e
			}
			p.Price = formatToman(price)
			p.Current = p.Code == lim.PlanCode
			d.Plans = append(d.Plans, p)
		}

		// درخواست باز (در انتظار بررسی)
		var orCode, orTitle, orDate string
		switch e := tx.QueryRowContext(ctx, `
			SELECT r.plan_code, COALESCE(p.title, r.plan_code), to_char(r.created_at, 'YYYY-MM-DD')
			  FROM upgrade_requests r LEFT JOIN plans p ON p.code = r.plan_code
			 WHERE r.tenant_id = $1 AND r.status = 'pending'
			 ORDER BY r.id DESC LIMIT 1`, u.TenantID).Scan(&orCode, &orTitle, &orDate); e {
		case nil:
			d.OpenRequest = &openRequest{PlanCode: orCode, PlanTitle: orTitle, CreatedAt: orDate}
		default:
			if e != sql.ErrNoRows {
				return nil
			}
		}

		// تاریخچه درخواست‌ها
		hrows, he := tx.QueryContext(ctx, `
			SELECT COALESCE(p.title, r.plan_code), r.status, to_char(r.created_at, 'YYYY-MM-DD')
			  FROM upgrade_requests r LEFT JOIN plans p ON p.code = r.plan_code
			 WHERE r.tenant_id = $1 ORDER BY r.id DESC LIMIT 5`, u.TenantID)
		if he == nil {
			defer hrows.Close()
			for hrows.Next() {
				var rr requestRow
				if e := hrows.Scan(&rr.PlanTitle, &rr.Status, &rr.CreatedAt); e == nil {
					rr.StatusText = requestStatusText(rr.Status)
					d.Requests = append(d.Requests, rr)
				}
			}
		}
		return nil
	})
	a.render(w, r, "panel", "billing", "پلن و صورتحساب — OmegaForm",
		"مقایسه پلن‌ها، مصرف فعلی و درخواست ارتقا.", d)
}

// RequestUpgrade ثبت درخواست ارتقای پلن (بدون درگاه پرداخت).
func (a *App) RequestUpgrade(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "مدیریت اشتراک و صورت‌حساب", u.CanManageWorkspace()) {
		return
	}
	code := strings.TrimSpace(r.FormValue("plan"))
	note := strings.TrimSpace(r.FormValue("note"))
	if len(note) > 400 {
		note = note[:400]
	}
	if code == "" {
		http.Redirect(w, r, "/app/billing?err=plan", http.StatusSeeOther)
		return
	}
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID},
		func(ctx context.Context, tx *sql.Tx) error {
			var ok bool
			if e := tx.QueryRowContext(ctx,
				`SELECT EXISTS (SELECT 1 FROM plans WHERE code = $1 AND is_active AND is_public)`,
				code).Scan(&ok); e != nil || !ok {
				return fmt.Errorf("پلن نامعتبر")
			}
			_, e := tx.ExecContext(ctx, `
				INSERT INTO upgrade_requests (tenant_id, user_id, plan_code, note)
				VALUES ($1, $2, $3, $4)`, u.TenantID, u.ID, code, note)
			return e
		})
	if err != nil {
		a.Log.Error("ثبت درخواست ارتقا ناموفق", "err", err)
		http.Redirect(w, r, "/app/billing?err=submit", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/app/billing?done=1", http.StatusSeeOther)
}

func requestStatusText(s string) string {
	switch s {
	case "pending":
		return "در انتظار بررسی"
	case "approved":
		return "تأییدشده"
	case "rejected":
		return "ردشده"
	}
	return s
}

func formatToman(v int64) string {
	if v == 0 {
		return "رایگان"
	}
	s := strconv.FormatInt(v, 10)
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	return string(out) + " تومان"
}

// ---------------------------------------------------------------------
//  کمکی‌ها
// ---------------------------------------------------------------------

func pathID(r *http.Request, name string) (int64, bool) {
	v := r.PathValue(name)
	if v == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (a *App) logAudit(ctx context.Context, u *auth.User, action, entity string, entityID int64) {
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `
			INSERT INTO audit_log (actor_id, actor_role, tenant_id, action, entity, entity_id)
			VALUES ($1,'customer',$2,$3,$4,$5)`, u.ID, u.TenantID, action, entity, entityID)
		return e
	})
}
