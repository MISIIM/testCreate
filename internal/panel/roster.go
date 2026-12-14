package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/xlsxread"
)

const rosterMaxRows = 500
const rosterDraftTTL = 15 * time.Minute

type rosterInputRow struct {
	Number int
	Values []string
}
type rosterHeader struct {
	Index int
	Label string
}
type rosterPreviewRow struct {
	Number  int
	Name    string
	Mobile  string
	Login   string
	Problem string
}
type rosterDraft struct {
	mu                                                 sync.Mutex
	Token                                              string
	ExamID, TenantID, UserID                           int64
	Expires                                            time.Time
	Headers                                            []rosterHeader
	NameCol, FirstCol, LastCol, MobileCol, PasswordCol int
	HasFirst, HasLast, HasPassword                     bool
	Rows                                               []rosterInputRow
	SelectedCol                                        int
	Preview                                            []rosterPreviewRow
	Errors                                             int
	Reviewed                                           bool
	GroupRows                                          []groupDraftRow
}
type rosterPreviewData struct {
	ExamID      int64
	ExamTitle   string
	Token       string
	Headers     []rosterHeader
	SelectedCol int
	Rows        []rosterPreviewRow
	Errors      int
	Reviewed    bool
	Error       string
}

var rosterDrafts = struct {
	sync.Mutex
	items map[string]*rosterDraft
}{items: make(map[string]*rosterDraft)}

func (a *App) rosterManager(w http.ResponseWriter, r *http.Request) (*auth.User, int64, bool) {
	u := a.need(w, r)
	if u == nil || !a.requireRole(w, r, "مدیریت فهرست شرکت‌کنندگان", u.CanOperate()) {
		return nil, 0, false
	}
	limits, err := a.LimitsOf(r.Context(), u.TenantID)
	if err != nil || !limits.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "وضعیت حساب اجازهٔ مدیریت فهرست را نمی‌دهد.")
		return nil, 0, false
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "آزمون پیدا نشد.")
		return nil, 0, false
	}
	var exists bool
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL)`, id, u.TenantID).Scan(&exists)
	})
	if err != nil || !exists {
		a.fail(w, r, http.StatusNotFound, "آزمون پیدا نشد.")
		return nil, 0, false
	}
	return u, id, true
}

// PreviewRosterFromParticipants adapts the roster preview workflow for the central participants page.
func (a *App) PreviewRosterFromParticipants(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		http.Error(w, "درخواست نامعتبر است", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	examID := strings.TrimSpace(r.FormValue("exam"))
	if examID == "" {
		http.Error(w, "آزمون را انتخاب کنید", http.StatusBadRequest)
		return
	}
	r.SetPathValue("id", examID)
	a.PreviewRoster(w, r)
}

// PreviewRoster accepts an XLSX and stages it in short-lived process memory.
// No participant rows are written until the organizer confirms the reviewed preview.
func (a *App) PreviewRoster(w http.ResponseWriter, r *http.Request) {
	u, id, ok := a.rosterManager(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		http.Error(w, "فایل نامعتبر یا بزرگ‌تر از ۱۲ مگابایت است", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "فایل Excel با پسوند XLSX را انتخاب کنید", http.StatusBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (12<<20)+1))
	if err != nil || len(data) > 12<<20 {
		http.Error(w, "حداکثر حجم فایل ۱۲ مگابایت است", http.StatusBadRequest)
		return
	}
	rows, err := xlsxread.Read(data, rosterMaxRows+1)
	if err != nil {
		http.Error(w, "فایل XLSX معتبر نیست؛ فایل باید شامل یک worksheet با حداکثر ۵۰۰ نفر باشد", http.StatusBadRequest)
		return
	}
	if len(rows) < 2 {
		http.Error(w, "فایل باید سطر عنوان و دست‌کم یک شرکت‌کننده داشته باشد", http.StatusBadRequest)
		return
	}
	draft, err := makeRosterDraft(rows, u.TenantID, u.ID, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !saveRosterDraft(draft) {
		http.Error(w, "ظرفیت پیش‌نمایش موقت پر است؛ چند دقیقه بعد دوباره تلاش کنید", http.StatusServiceUnavailable)
		return
	}
	defaultColumn := defaultRosterLoginColumn(draft)
	message := ""
	if defaultColumn >= 0 {
		reviewRosterDraft(draft, defaultColumn)
	} else {
		message = "ستون مناسبی برای نام کاربری پیدا نشد؛ فایل باید یک ستون شناسهٔ یکتا داشته باشد."
	}
	a.showRosterPreview(w, r, draft, message)
}

func makeRosterDraft(rows [][]string, tenantID, userID, examID int64) (*rosterDraft, error) {
	d := &rosterDraft{TenantID: tenantID, UserID: userID, ExamID: examID, Expires: time.Now().Add(rosterDraftTTL), NameCol: -1, FirstCol: -1, LastCol: -1, MobileCol: -1, PasswordCol: -1, SelectedCol: -1}
	for i, h := range rows[0] {
		label := strings.TrimSpace(h)
		if label == "" {
			label = fmt.Sprintf("ستون %d", i+1)
		}
		d.Headers = append(d.Headers, rosterHeader{i, label})
		switch normalizeHeader(h) {
		case "name":
			d.NameCol = i
		case "first_name":
			d.FirstCol = i
			d.HasFirst = true
		case "last_name":
			d.LastCol = i
			d.HasLast = true
		case "mobile":
			d.MobileCol = i
		case "password":
			d.PasswordCol = i
			d.HasPassword = true
		}
	}
	if d.NameCol < 0 && !d.HasFirst {
		return nil, fmt.Errorf("ستون «نام و نام خانوادگی» یا «نام» در سطر اول پیدا نشد")
	}
	if d.MobileCol < 0 {
		return nil, fmt.Errorf("ستون «موبایل» در سطر اول پیدا نشد")
	}
	for i, row := range rows[1:] {
		allBlank := true
		for _, v := range row {
			if strings.TrimSpace(v) != "" {
				allBlank = false
				break
			}
		}
		if allBlank {
			continue
		}
		d.Rows = append(d.Rows, rosterInputRow{Number: i + 2, Values: append([]string(nil), row...)})
	}
	if len(d.Rows) == 0 {
		return nil, fmt.Errorf("هیچ ردیف شرکت‌کننده‌ای در فایل وجود ندارد")
	}
	return d, nil
}

func defaultRosterLoginColumn(d *rosterDraft) int {
	for _, h := range d.Headers {
		if rosterLoginColumn(d, h.Index) && normalizeHeader(h.Label) == "identifier" {
			return h.Index
		}
	}
	for _, h := range d.Headers {
		n := normalizeHeader(h.Label)
		if rosterLoginColumn(d, h.Index) && (n == "username" || n == "user_name" || n == "student_code" || n == "student_number") {
			return h.Index
		}
	}
	for _, h := range d.Headers {
		if rosterLoginColumn(d, h.Index) && h.Index != d.MobileCol {
			return h.Index
		}
	}
	for _, h := range d.Headers {
		if rosterLoginColumn(d, h.Index) {
			return h.Index
		}
	}
	return -1
}

func rosterLoginColumn(d *rosterDraft, col int) bool {
	if col < 0 || col >= len(d.Headers) || col == d.PasswordCol || col == d.NameCol || (d.HasFirst && col == d.FirstCol) || (d.HasLast && col == d.LastCol) {
		return false
	}
	return true
}

func reviewRosterDraft(d *rosterDraft, col int) {
	d.SelectedCol = col
	d.Preview = nil
	d.Errors = 0
	if !rosterLoginColumn(d, col) {
		d.Errors = len(d.Rows)
		for _, row := range d.Rows {
			get := func(i int) string {
				if i < 0 || i >= len(row.Values) {
					return ""
				}
				return strings.TrimSpace(row.Values[i])
			}
			name := get(d.NameCol)
			if d.HasFirst {
				name = strings.TrimSpace(get(d.FirstCol) + " " + get(d.LastCol))
			}
			d.Preview = append(d.Preview, rosterPreviewRow{Number: row.Number, Name: name, Mobile: auth.NormalizeMobile(get(d.MobileCol)), Problem: "ستون نام کاربری نامعتبر است"})
		}
		return
	}
	seenLogin, seenMobile := map[string]int{}, map[string]int{}
	for _, row := range d.Rows {
		get := func(i int) string {
			if i < 0 || i >= len(row.Values) {
				return ""
			}
			return strings.TrimSpace(row.Values[i])
		}
		name := get(d.NameCol)
		if d.HasFirst {
			name = strings.TrimSpace(get(d.FirstCol) + " " + get(d.LastCol))
		}
		mobile := auth.NormalizeMobile(get(d.MobileCol))
		login := get(col)
		problem := ""
		if len([]rune(name)) < 2 || (d.HasFirst && d.HasLast && (get(d.FirstCol) == "" || get(d.LastCol) == "")) {
			problem = "نام یا نام خانوادگی ناقص است"
		}
		if !auth.ValidMobile(mobile) {
			problem = joinProblem(problem, "شماره موبایل نامعتبر است")
		}
		if len([]rune(login)) < 3 || len([]rune(login)) > 64 {
			problem = joinProblem(problem, "نام کاربری باید ۳ تا ۶۴ نویسه باشد")
		}
		if d.HasPassword && strings.TrimSpace(get(d.PasswordCol)) != "" && len([]rune(get(d.PasswordCol))) > 128 {
			problem = joinProblem(problem, "رمز عبور نباید بیش از ۱۲۸ نویسه باشد")
		}
		if first, ok := seenLogin[login]; login != "" && ok {
			problem = joinProblem(problem, fmt.Sprintf("نام کاربری تکراری است (ردیف %d)", first))
		} else if login != "" {
			seenLogin[login] = row.Number
		}
		if first, ok := seenMobile[mobile]; mobile != "" && ok {
			problem = joinProblem(problem, fmt.Sprintf("موبایل تکراری است (ردیف %d)", first))
		} else if mobile != "" {
			seenMobile[mobile] = row.Number
		}
		if problem != "" {
			d.Errors++
		}
		d.Preview = append(d.Preview, rosterPreviewRow{Number: row.Number, Name: name, Mobile: mobile, Login: login, Problem: problem})
	}
}
func joinProblem(a, b string) string {
	if a == "" {
		return b
	}
	return a + "؛ " + b
}

func saveRosterDraft(d *rosterDraft) bool {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return false
	}
	d.Token = hex.EncodeToString(b[:])
	rosterDrafts.Lock()
	defer rosterDrafts.Unlock()
	now := time.Now()
	for k, v := range rosterDrafts.items {
		if now.After(v.Expires) {
			delete(rosterDrafts.items, k)
		}
	}
	if len(rosterDrafts.items) >= 8 {
		return false
	}
	rosterDrafts.items[d.Token] = d
	token := d.Token
	time.AfterFunc(rosterDraftTTL, func() {
		rosterDrafts.Lock()
		delete(rosterDrafts.items, token)
		rosterDrafts.Unlock()
	})
	return true
}
func getRosterDraft(token string, u *auth.User, id int64) *rosterDraft {
	rosterDrafts.Lock()
	defer rosterDrafts.Unlock()
	d := rosterDrafts.items[token]
	if d == nil || time.Now().After(d.Expires) || d.UserID != u.ID || d.TenantID != u.TenantID || d.ExamID != id {
		if d != nil && time.Now().After(d.Expires) {
			delete(rosterDrafts.items, token)
		}
		return nil
	}
	return d
}
func rosterDraftActive(d *rosterDraft) bool {
	rosterDrafts.Lock()
	defer rosterDrafts.Unlock()
	return rosterDrafts.items[d.Token] == d && time.Now().Before(d.Expires)
}

func (a *App) showRosterPreview(w http.ResponseWriter, r *http.Request, d *rosterDraft, message string) {
	selectable := make([]rosterHeader, 0, len(d.Headers))
	for _, h := range d.Headers {
		if rosterLoginColumn(d, h.Index) {
			selectable = append(selectable, h)
		}
	}
	data := rosterPreviewData{ExamID: d.ExamID, Token: d.Token, Headers: selectable, SelectedCol: d.SelectedCol, Rows: d.Preview, Errors: d.Errors, Reviewed: d.Reviewed, Error: message}
	_ = a.DB.InScope(r.Context(), db.Scope{TenantID: d.TenantID, UserID: d.UserID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT title FROM exams WHERE id=$1 AND tenant_id=$2`, d.ExamID, d.TenantID).Scan(&data.ExamTitle)
	})
	a.render(w, r, "panel", "roster_preview", "پیش‌نمایش فهرست شرکت‌کنندگان — OmegaForm", "بررسی فایل پیش از ثبت", data)
}

func (a *App) ReviewRoster(w http.ResponseWriter, r *http.Request) {
	u, id, ok := a.rosterManager(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "درخواست نامعتبر است", 400)
		return
	}
	d := getRosterDraft(r.FormValue("draft"), u, id)
	if d == nil {
		http.Error(w, "پیش‌نمایش منقضی شده؛ فایل را دوباره بارگذاری کنید", http.StatusGone)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !rosterDraftActive(d) {
		http.Error(w, "پیش‌نمایش منقضی شده یا قبلاً ثبت شده است", http.StatusGone)
		return
	}
	col, err := strconv.Atoi(r.FormValue("login_column"))
	if err != nil {
		a.showRosterPreview(w, r, d, "ستون نام کاربری را انتخاب کنید")
		return
	}
	reviewRosterDraft(d, col)
	d.Reviewed = true
	a.showRosterPreview(w, r, d, "")
}

func (a *App) CommitRoster(w http.ResponseWriter, r *http.Request) {
	u, id, ok := a.rosterManager(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "درخواست نامعتبر است", 400)
		return
	}
	d := getRosterDraft(r.FormValue("draft"), u, id)
	if d == nil {
		http.Error(w, "پیش‌نمایش منقضی شده؛ فایل را دوباره بارگذاری کنید", http.StatusGone)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !rosterDraftActive(d) {
		http.Error(w, "پیش‌نمایش منقضی شده یا قبلاً ثبت شده است", http.StatusGone)
		return
	}
	col, err := strconv.Atoi(r.FormValue("login_column"))
	if err != nil {
		a.showRosterPreview(w, r, d, "ستون نام کاربری نامعتبر است")
		return
	}
	if !d.Reviewed || d.SelectedCol != col {
		a.showRosterPreview(w, r, d, "ابتدا ستون نام کاربری را بررسی و پیش‌نمایش را تأیید کنید")
		return
	}
	reviewRosterDraft(d, col)
	if d.Errors > 0 {
		a.showRosterPreview(w, r, d, "ردیف‌های نامعتبر را اصلاح کنید یا فایل را دوباره بارگذاری کنید")
		return
	}
	type participant struct{ name, mobile, login, password, hash string }
	items := make([]participant, 0, len(d.Rows))
	for _, row := range d.Rows {
		get := func(i int) string {
			if i < 0 || i >= len(row.Values) {
				return ""
			}
			return row.Values[i]
		}
		name := strings.TrimSpace(get(d.NameCol))
		if d.HasFirst {
			name = strings.TrimSpace(get(d.FirstCol) + " " + get(d.LastCol))
		}
		mobile := auth.NormalizeMobile(strings.TrimSpace(get(d.MobileCol)))
		login := strings.TrimSpace(get(col))
		password := ""
		if d.HasPassword {
			password = get(d.PasswordCol)
		}
		if strings.TrimSpace(password) == "" {
			password, err = randomRosterPassword()
			if err != nil {
				a.showRosterPreview(w, r, d, "ساخت رمز تصادفی ناموفق شد؛ دوباره تلاش کنید")
				return
			}
		}
		if len([]rune(password)) > 128 {
			a.showRosterPreview(w, r, d, "رمز عبور نمی‌تواند بیشتر از ۱۲۸ نویسه باشد")
			return
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			a.showRosterPreview(w, r, d, "درهم‌سازی رمز ناموفق شد")
			return
		}
		items = append(items, participant{name, mobile, login, password, hash})
	}
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var lockedID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, u.TenantID).Scan(&lockedID); err != nil {
			return err
		}
		var planLimit int
		if err := tx.QueryRowContext(ctx, `SELECT max_participants_per_exam FROM v_tenant_effective_plan WHERE tenant_id=$1`, u.TenantID).Scan(&planLimit); err != nil {
			return err
		}
		if planLimit > 0 && len(items) > planLimit {
			return errPlanParticipantLimit
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM exam_roster WHERE exam_id=$1 AND tenant_id=$2`, id, u.TenantID); err != nil {
			return err
		}
		for _, p := range items {
			if _, err := tx.ExecContext(ctx, `INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,$3,$4,$5,$6)`, u.TenantID, id, p.name, p.mobile, p.login, p.hash); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE exams SET settings=jsonb_set(COALESCE(settings,'{}'::jsonb),'{access_mode}','"password"'::jsonb,true) WHERE id=$1 AND tenant_id=$2`, id, u.TenantID)
		return err
	})
	if err != nil {
		if errors.Is(err, errPlanParticipantLimit) {
			a.showRosterPreview(w, r, d, "تعداد افراد فایل از ظرفیت پلن این آزمون بیشتر است؛ فهرست قبلی حفظ شد.")
			return
		}
		a.Log.Error("Failed to save exam roster", "err", err, "exam", id)
		a.showRosterPreview(w, r, d, "ثبت فهرست ناموفق بود؛ فهرست قبلی حفظ شده است")
		return
	}
	rosterDrafts.Lock()
	delete(rosterDrafts.items, d.Token)
	rosterDrafts.Unlock()
	var output bytes.Buffer
	writer := csv.NewWriter(&output)
	_ = writer.Write([]string{"name", "mobile", "username", "password"})
	for _, p := range items {
		_ = writer.Write([]string{csvSafeCell(p.name), csvSafeCell(p.mobile), csvSafeCell(p.login), csvSafeCell(p.password)})
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		http.Error(w, "ساخت خروجی اطلاعات ورود ناموفق بود", 500)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=exam-%d-credentials.csv", id))
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	_, _ = w.Write(output.Bytes())
}

func randomRosterPassword() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func csvSafeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	if strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") {
		return "'" + s
	}
	return s
}

func normalizeHeader(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "‌", " ")))
	s = strings.NewReplacer(" ", "_", "-", "_").Replace(s)
	s = strings.NewReplacer("full_name", "name", "fullname", "name", "نام_کامل", "name", "نام_و_نام_خانوادگی", "name", "نام_خانوادگی", "last_name", "نام", "first_name", "mobile_number", "mobile", "phone_number", "mobile", "phone", "mobile", "موبایل", "mobile", "تلفن", "mobile", "شماره_موبایل", "mobile", "national_id", "identifier", "student_id", "identifier", "کد_ملی", "identifier", "شناسه", "identifier", "رمز_عبور", "password", "رمز", "password", "نام_کاربری", "username").Replace(s)
	return s
}
