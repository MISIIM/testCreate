package panel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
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
	if dateStr == "" || clockStr == "" {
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
	ExamsTotal         int
	ExamsWithQuestions int
	QuickStepsDone     int
	QuickProgress      int
	NextActionURL      string
	NextActionLabel    string
	ExamsPublished     int
	AttemptsTotal      int
	Attempts24h        int
	PendingGrading     int
	ActiveExams        int
	MaxActiveExams     int
	StorageMB          int
	MaxStorageMB       int
	Recent             []ExamRow
	Limits             Limits
	CanCreate          bool
	CanOperate         bool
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
		a.Log.Error("Failed to read plan", "err", err)
		a.fail(w, r, 500, "خواندن اطلاعات پلن ناموفق بود.")
		return
	}
	d.Limits = lim
	d.MaxActiveExams = lim.MaxActiveExams
	d.MaxStorageMB = lim.MaxStorageMB
	d.CanCreate = lim.CanWrite() && u != nil && u.CanOperate()
	d.CanOperate = u.CanOperate()

	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_ = tx.QueryRowContext(ctx, `
			SELECT count(*),
			       count(*) FILTER (WHERE e.status = 'published'),
			       count(*) FILTER (WHERE e.status = 'published'),
			       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM questions q WHERE q.exam_id=e.id AND q.deleted_at IS NULL))
			  FROM exams e WHERE e.tenant_id = $1 AND e.deleted_at IS NULL`, u.TenantID).
			Scan(&d.ExamsTotal, &d.ExamsPublished, &d.ActiveExams, &d.ExamsWithQuestions)
		_ = tx.QueryRowContext(ctx,
			`SELECT count(*), count(*) FILTER (WHERE created_at > now() - interval '24 hours')
			   FROM attempts WHERE tenant_id = $1 AND deleted_at IS NULL`, u.TenantID).
			Scan(&d.AttemptsTotal, &d.Attempts24h)
		_ = tx.QueryRowContext(ctx,
			`SELECT count(*) FROM attempts WHERE tenant_id = $1 AND status = 'pending_manual'`,
			u.TenantID).Scan(&d.PendingGrading)
		_ = tx.QueryRowContext(ctx,
			`SELECT COALESCE(CEIL(SUM(size_bytes)::numeric / 1048576),0)::int FROM files WHERE tenant_id=$1`,
			u.TenantID).Scan(&d.StorageMB)
		d.Recent = queryExams(ctx, tx, u.TenantID, 5)
		return nil
	})

	if d.ExamsTotal > 0 {
		d.QuickStepsDone++
	}
	if d.ExamsWithQuestions > 0 {
		d.QuickStepsDone++
	}
	if d.ExamsPublished > 0 {
		d.QuickStepsDone++
	}
	d.QuickProgress = d.QuickStepsDone * 100 / 3
	switch {
	case !lim.CanWrite():
		d.NextActionURL, d.NextActionLabel = "/app/billing", "بررسی پلن"
	case !u.CanOperate():
		d.NextActionURL, d.NextActionLabel = "/app/exams", "مشاهده آزمون‌ها"
	case d.ExamsTotal == 0:
		d.NextActionURL, d.NextActionLabel = "/app/exams/new", "ساخت اولین آزمون"
	case d.ExamsWithQuestions == 0:
		d.NextActionURL, d.NextActionLabel = "/app/exams", "افزودن سؤال به آزمون"
	case d.ExamsPublished == 0:
		d.NextActionURL, d.NextActionLabel = "/app/exams", "انتشار آزمون"
	default:
		d.NextActionURL, d.NextActionLabel = "/app/exams/new", "ساخت آزمون جدید"
	}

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
	// Q عبارت جست‌وجو (در عنوان، کد شرکت و وضعیت) و Page شماره صفحه جاری است.
	Q     string
	Page  int
	Pages int
	Total int
	// PrevURL/NextURL فقط وقتی پر می‌شوند که صفحه قبل/بعد وجود دارد.
	PrevURL string
	NextURL string
}

// Exams فهرست آزمون‌ها با جست‌وجو و صفحه‌بندی.
// پیش از این فقط ۱۰۰ آزمون آخر نمایش داده می‌شد و هیچ راهی برای یافتن
// آزمون قدیمی‌تر یا جست‌وجو روی عنوان نبود.
func (a *App) Exams(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 80 {
		q = string([]rune(q)[:80])
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	const perPage = 25
	d := examsData{Limits: lim, Filter: r.URL.Query().Get("status"), Q: q, Page: page}
	d.CanCreate = lim.CanWrite() && u.CanOperate()

	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		d.Total, d.Exams = queryExamsPaged(ctx, tx, u.TenantID, q, page, perPage)
		return nil
	})
	d.Pages = (d.Total + perPage - 1) / perPage
	if d.Pages < 1 {
		d.Pages = 1
	}
	if d.Page > d.Pages {
		d.Page = d.Pages
	}
	// لینک‌های صفحه قبل/بعد (با حفظ q)
	link := func(p int) string {
		vs := url.Values{}
		if q != "" {
			vs.Set("q", q)
		}
		if d.Filter != "" {
			vs.Set("status", d.Filter)
		}
		if p > 1 {
			vs.Set("page", strconv.Itoa(p))
		}
		if len(vs) == 0 {
			return "/app/exams"
		}
		return "/app/exams?" + vs.Encode()
	}
	if d.Page > 1 {
		d.PrevURL = link(d.Page - 1)
	}
	if d.Page < d.Pages {
		d.NextURL = link(d.Page + 1)
	}
	a.render(w, r, "panel", "exams", "آزمون‌ها — OmegaForm",
		"ساخت و مدیریت آزمون‌های آنلاین.", d)
}

// queryExamsPaged نسخه صفحه‌بندی‌شده فهرست آزمون‌هاست. کل ردیف‌های منطبق هم
// برگردانده می‌شود تا شمارنده صفحه درست باشد.
func queryExamsPaged(ctx context.Context, tx *sql.Tx, tenantID int64, q string, page, perPage int) (int, []ExamRow) {
	pattern := "%" + q + "%"
	var total int
	where := `e.tenant_id = $1 AND e.deleted_at IS NULL`
	args := []any{tenantID}
	if q != "" {
		where += ` AND (e.title ILIKE $2 OR e.unique_code ILIKE $2 OR e.status ILIKE $2)`
		args = append(args, pattern)
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM exams e WHERE `+where, args...).Scan(&total); err != nil {
		return 0, nil
	}
	args = append(args, perPage, (page-1)*perPage)
	rows, err := tx.QueryContext(ctx, `
		SELECT e.id, e.title, e.unique_code, e.status, e.duration_minutes,
		       e.starts_at, e.ends_at, e.created_at,
		       (SELECT count(*) FROM questions q WHERE q.exam_id = e.id AND q.deleted_at IS NULL),
		       (SELECT count(*) FROM attempts  a WHERE a.exam_id = e.id AND a.deleted_at IS NULL)
		  FROM exams e
		 WHERE `+where+`
		 ORDER BY e.created_at DESC
		 LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return total, nil
	}
	defer rows.Close()
	var out []ExamRow
	for rows.Next() {
		var e ExamRow
		var starts, ends, created time.Time
		if err := rows.Scan(&e.ID, &e.Title, &e.Code, &e.Status, &e.Duration,
			&starts, &ends, &created, &e.Questions, &e.Attempts); err != nil {
			return total, out
		}
		e.StartsAt, e.EndsAt, e.CreatedAt = fmtLocal(starts), fmtLocal(ends), fmtLocal(created)
		out = append(out, e)
	}
	return total, out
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
	Errors   Errors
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
		a.fail(w, r, http.StatusForbidden, "پلن فعلی اجازه ساخت آزمون جدید نمی‌دهد.")
		return
	}
	now := time.Now()
	startAt := now.Add(24 * time.Hour)
	endAt := now.Add(48 * time.Hour)
	a.render(w, r, "panel", "exam_new", "آزمون جدید — OmegaForm",
		"ساخت آزمون آنلاین جدید.", newExamData{
			Limits: lim,
			Defaults: map[string]string{
				"starts_date":      fmtJalaliDate(startAt),
				"starts_time":      fmtJalaliClock(startAt),
				"ends_date":        fmtJalaliDate(endAt),
				"ends_time":        fmtJalaliClock(endAt),
				"duration_minutes": "60", "show_result": "on", "shuffle": "on", "allow_back": "yes", "monitor_mode": "count", "monitor_limit": "3",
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
		a.fail(w, r, http.StatusForbidden, "پلن فعلی اجازه ساخت آزمون جدید نمی‌دهد.")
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
	// Older integrations omitted these fields to select the historical defaults.
	// The browser form includes a marker so an unchecked box is distinguishable.
	showResult, shuffle := r.FormValue("show_result") != "off", r.FormValue("shuffle") != "off"
	if r.FormValue("exam_options_present") == "1" {
		showResult, shuffle = r.FormValue("show_result") == "on", r.FormValue("shuffle") == "on"
	}
	oneAttempt := r.FormValue("one_attempt_only") == "on"
	backValue := r.FormValue("allow_back")
	allowBack := backValue != "no"
	monitorMode, monitorLimit, monitorErr := parseMonitor(r.FormValue("monitor_mode"), r.FormValue("monitor_limit"))
	checkedValue := func(value bool) string {
		if value {
			return "on"
		}
		return ""
	}

	fail := func(errs Errors) {
		a.render(w, r, "panel", "exam_new", "آزمون جدید — OmegaForm", "", newExamData{
			Limits: lim, Error: errs.First(), Errors: errs,
			Defaults: map[string]string{
				"starts_date": startsDate, "starts_time": startsTime,
				"ends_date": endsDate, "ends_time": endsTime,
				"title": title, "description": desc,
				"duration_minutes": r.FormValue("duration_minutes"),
				"negative_ratio":   negStr,
				"access_mode":      r.FormValue("access_mode"),
				"show_result":      checkedValue(showResult), "shuffle": checkedValue(shuffle), "one_attempt_only": checkedValue(oneAttempt), "allow_back": backValue, "monitor_mode": r.FormValue("monitor_mode"), "monitor_limit": r.FormValue("monitor_limit"),
			},
		})
	}

	// همه خطاها یک‌بار جمع می‌شوند تا کاربر چند دور فرم را اصلاح نکند.
	var errs Errors
	if monitorErr != nil {
		errs.Add("monitor", "حالت نظارت و تعداد مجاز خروج (۰ تا ۱۰۰) را بررسی کنید.")
	}
	if backValue != "" && backValue != "yes" && backValue != "no" {
		errs.Add("allow_back", "تنظیم بازگشت معتبر نیست.")
	}
	if n := len([]rune(title)); n < 3 || n > 200 {
		errs.Add("title", "عنوان آزمون باید بین ۳ تا ۲۰۰ کاراکتر باشد.")
	}
	if duration < 1 || duration > 600 {
		errs.Add("duration_minutes", "مدت آزمون باید بین ۱ تا ۶۰۰ دقیقه باشد.")
	}
	starts, ends, scheduleErrors := validateSchedule(startsDate, startsTime, startsLegacy, endsDate, endsTime, endsLegacy)
	for _, field := range scheduleErrors {
		errs.Add(field.Field, field.Msg)
	}
	if !errs.Empty() {
		fail(errs)
		return
	}
	neg := 0.0
	if negStr != "" {
		if v, e := strconv.ParseFloat(negStr, 64); e == nil && v >= 0 && v <= 1 {
			neg = v
		}
	}
	accessMode := r.FormValue("access_mode")
	if accessMode != "open" && accessMode != "password" {
		accessMode = "open"
	}
	settings := fmt.Sprintf(`{"one_attempt_only":%t,"show_result":%t,"shuffle":%t,"allow_back":%t,"monitor_mode":%q,"monitor_limit":%d,"require_password":false,"access_mode":%q}`,
		oneAttempt, showResult, shuffle, allowBack, monitorMode, monitorLimit, accessMode)

	var id int64
	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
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
		a.Log.Error("Failed to create exam", "err", err)
		var e Errors
		e.Add("form", "ذخیره آزمون ناموفق بود؛ کمی بعد دوباره تلاش کن.")
		fail(e)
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
	ID               int64
	Type             string
	Body             string
	ImageURL         string
	ImageDescription sql.NullString
	Score            float64
	Options          int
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
	Exam                  ExamRow
	Desc                  string
	StartsDate            string
	StartsTime            string
	EndsDate              string
	EndsTime              string
	ScheduleEditable      bool
	DraftSettingsEditable bool
	CanEditQuestion       bool
	HasAnyAttempt         bool
	ScheduleNotice        string
	NavigationNotice      string
	MonitorMode           string
	MonitorLimit          int
	MonitorNotice         string
	QuestionNotice        string
	ScheduleErrors        Errors
	Negative              float64
	OneAttempt            bool
	AllowBack             bool
	Questions             []questionRow
	Limits                Limits
	PublicURL             string
	CanEdit               bool
	CanManageRoster       bool
	RosterCount           int
	AccessMode            string
	AvgScore              string
}

// ExamDetail صفحه یک آزمون.
func (a *App) ExamDetail(w http.ResponseWriter, r *http.Request) {
	a.renderExamDetail(w, r, nil, nil)
}

// Validation failures re-render the same authenticated detail page, without
// placing submitted form values in a URL or losing the user's corrections.
func (a *App) renderExamDetail(w http.ResponseWriter, r *http.Request, scheduleErrors Errors, values map[string]string) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "آزمون یافت نشد.")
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
			       (SELECT count(*) FROM attempts  a WHERE a.exam_id = e.id AND a.deleted_at IS NULL),
			       EXISTS (SELECT 1 FROM attempts a WHERE a.exam_id=e.id)
			  FROM exams e WHERE e.id = $1 AND e.tenant_id = $2 AND e.deleted_at IS NULL`,
			id, u.TenantID).Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status,
			&d.Exam.Duration, &starts, &ends, &created, &d.Desc, &d.Negative, &settings,
			&d.Exam.Questions, &d.Exam.Attempts, &d.HasAnyAttempt)
		if err != nil {
			return err
		}
		d.Exam.StartsAt, d.Exam.EndsAt, d.Exam.CreatedAt = fmtLocal(starts), fmtLocal(ends), fmtLocal(created)
		d.StartsDate, d.StartsTime = fmtJalaliDate(starts), fmtJalaliClock(starts)
		d.EndsDate, d.EndsTime = fmtJalaliDate(ends), fmtJalaliClock(ends)
		d.OneAttempt = strings.Contains(string(settings), `"one_attempt_only":true`)
		var access struct {
			Mode      string `json:"access_mode"`
			AllowBack *bool  `json:"allow_back"`
		}
		_ = json.Unmarshal(settings, &access)
		d.AccessMode = access.Mode
		d.AllowBack = access.AllowBack == nil || *access.AllowBack
		d.MonitorMode, d.MonitorLimit = readMonitor(settings)
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM exam_roster WHERE exam_id=$1 AND tenant_id=$2`, id, u.TenantID).Scan(&d.RosterCount); err != nil {
			return err
		}

		rows, e := tx.QueryContext(ctx, `
			SELECT id, type, body_html_clean, COALESCE(image_file_id::text,''), image_description, score, COALESCE(jsonb_array_length(options),0)
			  FROM questions WHERE exam_id = $1 AND deleted_at IS NULL
			 ORDER BY sort_order`, id)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var q questionRow
			var imageID string
			if e := rows.Scan(&q.ID, &q.Type, &q.Body, &imageID, &q.ImageDescription, &q.Score, &q.Options); e != nil {
				return e
			}
			if imageID != "" {
				q.ImageURL = "/media/" + imageID
			}
			d.Questions = append(d.Questions, q)
		}
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	if err != nil {
		a.Log.Error("Failed to read exam", "err", err)
		a.fail(w, r, 500, "خواندن آزمون ناموفق بود.")
		return
	}
	d.PublicURL = a.PublicURL(d.Exam.Code)
	d.CanEdit = d.Exam.Status != "published" && !d.HasAnyAttempt && lim.CanWrite() && u.CanOperate()
	d.CanEditQuestion = !d.HasAnyAttempt && lim.CanWrite() && u.CanOperate()
	d.CanManageRoster = u.CanOperate() && lim.CanWrite()
	d.ScheduleEditable = lim.CanWrite() && u.CanOperate()
	d.DraftSettingsEditable = d.Exam.Status == "draft" && lim.CanWrite() && u.CanOperate()
	if r.URL.Query().Get("question") == "updated" {
		d.QuestionNotice = "تغییرات سؤال ذخیره شد."
	}
	if r.URL.Query().Get("monitoring") == "saved" {
		d.MonitorNotice = "تنظیمات نظارت به‌روزرسانی شد."
	}
	if r.URL.Query().Get("navigation") == "saved" {
		d.NavigationNotice = "تنظیم بازگشت به‌روزرسانی شد."
	}
	switch r.URL.Query().Get("schedule") {
	case "saved":
		d.ScheduleNotice = "زمان‌بندی آزمون به‌روزرسانی شد."
	case "invalid":
		d.ScheduleNotice = "تاریخ یا ساعت واردشده معتبر نیست؛ مقدارها را بررسی کنید."
	case "range":
		d.ScheduleNotice = "زمان پایان باید بعد از زمان شروع باشد."
	case "locked":
		d.ScheduleNotice = "زمان‌بندی این آزمون در وضعیت فعلی قابل تغییر نیست."
	}
	if len(scheduleErrors) > 0 {
		if d.ScheduleEditable {
			d.ScheduleErrors = scheduleErrors
			d.ScheduleNotice = "لطفاً تاریخ و ساعت‌های مشخص‌شده را اصلاح کنید."
			d.StartsDate, d.StartsTime = values["starts_date"], values["starts_time"]
			d.EndsDate, d.EndsTime = values["ends_date"], values["ends_time"]
		} else {
			d.ScheduleNotice = "زمان‌بندی این آزمون در وضعیت فعلی قابل تغییر نیست."
		}
	}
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
	Errors Errors
	// Values مقادیر ارسالی را نگه می‌دارد تا پس از خطا فرم خالی نشود.
	Values map[string]string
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
		a.fail(w, r, 404, "آزمون یافت نشد.")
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
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	var hasAttempt bool
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempts WHERE exam_id=$1)`, id).Scan(&hasAttempt)
	})
	if err != nil {
		a.fail(w, r, 500, "بررسی وضعیت آزمون ناموفق بود.")
		return
	}
	if d.Exam.Status == "published" || hasAttempt {
		a.fail(w, r, http.StatusConflict, "افزودن سؤال به آزمون منتشرشده یا دارای تلاش مجاز نیست.")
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
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	modalRequest := r.Header.Get("X-Question-Dialog") == "1"
	writeJSON := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	lim, limitErr := a.LimitsOf(r.Context(), u.TenantID)
	if limitErr != nil || !lim.CanWrite() {
		if modalRequest {
			writeJSON(http.StatusForbidden, map[string]string{"message": "حساب اجازه افزودن سؤال ندارد."})
		} else {
			a.fail(w, r, http.StatusForbidden, "حساب اجازه افزودن سؤال ندارد.")
		}
		return
	}
	// محدودیت بدنه برای محافظت از حافظه و دیسک موقت هنگام multipart upload.
	r.Body = http.MaxBytesReader(w, r.Body, 22<<20)
	var parseErr error
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		parseErr = r.ParseMultipartForm(1 << 20)
	} else {
		parseErr = r.ParseForm()
	}
	if parseErr != nil {
		const msg = "حجم درخواست یا تصویر بیش از حد مجاز است (حداکثر ۱۰ مگابایت برای تصویر)."
		if modalRequest {
			writeJSON(http.StatusRequestEntityTooLarge, map[string]string{"message": msg})
			return
		}
		http.Error(w, msg, http.StatusRequestEntityTooLarge)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	ctx := r.Context()
	qtype := r.FormValue("type")
	body := strings.TrimSpace(r.FormValue("body"))
	scoreStr := r.FormValue("score")
	if qtype != "single_choice" && qtype != "multi_choice" && qtype != "descriptive" {
		qtype = "single_choice"
	}
	// مقادیر فرم پیش از اعتبارسنجی نگه داشته می‌شوند تا در بازنمایش فرم خالی نشود.
	vals := map[string]string{
		"type":              qtype,
		"body":              body,
		"score":             scoreStr,
		"image_kind":        r.FormValue("image_kind"),
		"image_description": r.FormValue("image_description"),
	}
	for i := 0; i < 6; i++ {
		if i < len(r.Form["opt_text"]) {
			vals[fmt.Sprintf("opt%d", i)] = r.Form["opt_text"][i]
		}
	}
	for _, selected := range r.Form["opt_correct"] {
		if i, err := strconv.Atoi(selected); err == nil && i >= 0 && i < 6 {
			vals[fmt.Sprintf("cor%d", i)] = "on"
		}
	}
	d := newQuestionData{ExamID: id, Values: vals}
	_ = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT id, title, unique_code, status FROM exams
			WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`, id, u.TenantID).
			Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status)
	})
	fail := func(errs Errors) {
		d.Error = errs.First()
		d.Errors = errs
		if modalRequest {
			writeJSON(http.StatusUnprocessableEntity, map[string]any{"errors": errs, "message": errs.First()})
			return
		}
		a.render(w, r, "panel", "question_new", "سوال جدید — OmegaForm", "", d)
	}
	var errs Errors
	score, _ := strconv.ParseFloat(strings.ReplaceAll(scoreStr, "٫", "."), 64)
	if score < 0.25 || score > 100 {
		if strings.TrimSpace(scoreStr) != "" {
			errs.Add("score", "بارم باید بین ۰٫۲۵ تا ۱۰۰ باشد.")
		}
		score = 1
	}

	texts := r.Form["opt_text"]
	correct := map[string]bool{}
	for _, v := range r.Form["opt_correct"] {
		correct[v] = true
	}

	var options, answerKey string
	if qtype == "descriptive" {
		if !errs.Empty() {
			fail(errs)
			return
		}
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
			errs.Add("options", "حداقل دو گزینه لازم است.")
		}
		correctCount := 0
		for _, k := range keys {
			if k {
				correctCount++
			}
		}
		if correctCount == 0 {
			errs.Add("options", "حداقل یک گزینه را به‌عنوان پاسخ درست علامت بزن.")
		} else if qtype == "single_choice" && correctCount != 1 {
			errs.Add("options", "در سؤال تک‌گزینه‌ای فقط یک پاسخ درست می‌تواند وجود داشته باشد.")
		}
		if !errs.Empty() {
			fail(errs)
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

	pic, picErr := a.prepareQuestionImage(r)
	if picErr != nil {
		errs.Add("image", picErr.Error())
		fail(errs)
		return
	}
	if strings.TrimSpace(body) == "" && pic == nil {
		errs.Add("body", "متن یا تصویر سؤال را وارد کنید.")
		fail(errs)
		return
	}

	var imageDescription any
	if pic != nil && (r.FormValue("image_kind") != "" || strings.TrimSpace(r.FormValue("image_description")) != "") {
		description, validationError := validateImageDescription(r.FormValue("image_kind"), r.FormValue("image_description"), body)
		if validationError != "" {
			_ = os.Remove(pic.Path)
			errs.Add("image_description", validationError)
			fail(errs)
			return
		}
		imageDescription = description
	}

	var storageLimitBytes int64
	if pic != nil {
		lim, limitErr := a.LimitsOf(ctx, u.TenantID)
		if limitErr != nil {
			_ = os.Remove(pic.Path)
			a.fail(w, r, 500, "بررسی فضای ذخیره‌سازی ناموفق بود.")
			return
		}
		storageLimitBytes = int64(lim.MaxStorageMB) << 20
	}
	var quotaExceeded, examLocked bool
	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var status string
		if e := tx.QueryRowContext(ctx, `SELECT status FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, u.TenantID).Scan(&status); e != nil {
			return e
		}
		var hasAttempt bool
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempts WHERE exam_id=$1)`, id).Scan(&hasAttempt); e != nil {
			return e
		}
		if status == "published" || hasAttempt {
			examLocked = true
			return errors.New("exam locked")
		}
		if pic != nil {
			var used int64
			if e := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes),0) FROM files WHERE tenant_id=$1`, u.TenantID).Scan(&used); e != nil {
				return e
			}
			if storageLimitBytes <= 0 || used+pic.Size > storageLimitBytes {
				quotaExceeded = true
				return errors.New("سهمیه فضای ذخیره‌سازی تکمیل شده است")
			}
		}
		var order int
		if e := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(sort_order),0)+1 FROM questions WHERE exam_id = $1`, id).Scan(&order); e != nil {
			return e
		}
		if pic != nil {
			if e := pic.insert(ctx, tx, u.TenantID, u.ID); e != nil {
				return e
			}
		}
		_, e := tx.ExecContext(ctx, `
			INSERT INTO questions (exam_id, type, body_html, body_html_clean, options, answer_key,
			                       score, sort_order, image_file_id, image_description)
			VALUES ($1,$2,$3,$3,$4::jsonb,$5::jsonb,$6,$7,$8,$9)`,
			id, qtype, body, options, answerKey, score, order, nullableImageID(pic), imageDescription)
		return e
	})
	if err != nil {
		if pic != nil {
			_ = os.Remove(pic.Path)
		}
		if examLocked {
			if modalRequest {
				writeJSON(http.StatusConflict, map[string]string{"message": "افزودن سؤال به آزمون منتشرشده یا دارای تلاش ممکن نیست."})
			} else {
				a.fail(w, r, http.StatusConflict, "افزودن سؤال به آزمون منتشرشده یا دارای تلاش ممکن نیست.")
			}
			return
		}
		if quotaExceeded {
			var e Errors
			e.Add("image", "فضای ذخیره‌سازی حساب کافی نیست؛ تصویر را کوچک‌تر کنید یا فضای حساب را افزایش دهید.")
			fail(e)
			return
		}
		a.Log.Error("Failed to save question", "err", err)
		var e Errors
		e.Add("form", "ذخیره سوال ناموفق بود؛ دوباره تلاش کن.")
		fail(e)
		return
	}
	if modalRequest {
		writeJSON(http.StatusCreated, map[string]bool{"created": true})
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
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, err := a.LimitsOf(ctx, u.TenantID)
	if err != nil {
		a.fail(w, r, 500, "خواندن پلن ناموفق بود.")
		return
	}
	if !lim.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "وضعیت حساب اجازه انتشار آزمون نمی‌دهد.")
		return
	}

	var problems []string
	err = a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		// Publication and question insertion take the same lock before reading state.
		var lockedID int64
		if e := tx.QueryRowContext(ctx, `SELECT id FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, u.TenantID).Scan(&lockedID); e != nil {
			return e
		}
		var status string
		var questions, rosterCount int
		var starts, ends time.Time
		var settings []byte
		if e := tx.QueryRowContext(ctx, `
			SELECT status,
			       (SELECT count(*) FROM questions q WHERE q.exam_id = e.id AND q.deleted_at IS NULL),
			       (SELECT count(*) FROM exam_roster p WHERE p.exam_id=e.id AND p.tenant_id=e.tenant_id),
			       starts_at, ends_at, settings
			  FROM exams e WHERE e.id = $1 AND tenant_id = $2 AND deleted_at IS NULL`,
			id, u.TenantID).Scan(&status, &questions, &rosterCount, &starts, &ends, &settings); e != nil {
			return e
		}
		if status != "draft" {
			problems = append(problems, "این آزمون قبلاً منتشر شده است.")
			return nil
		}
		if questions == 0 {
			problems = append(problems, "آزمون بدون سوال قابل انتشار نیست.")
		}
		var access struct {
			Mode string `json:"access_mode"`
		}
		_ = json.Unmarshal(settings, &access)
		if access.Mode == "password" && rosterCount == 0 {
			problems = append(problems, "برای آزمون محدود، ابتدا فهرست شرکت‌کنندگان را در بخش مدیریت فهرست بارگذاری کنید.")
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
		a.Log.Error("Failed to publish exam", "err", err)
		a.fail(w, r, 500, "انتشار آزمون ناموفق بود.")
		return
	}
	if len(problems) > 0 {
		a.fail(w, r, http.StatusUnprocessableEntity, strings.Join(problems, " "))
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
			a.Log.Info("Duplicate trial rejected", "tenant_id", u.TenantID)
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

// Close آزمون منتشرشده را پس از تأیید کاربر می‌بندد.
func (a *App) Close(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "بستن آزمون", u.CanOperate()) {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "آزمون یافت نشد.")
		return
	}
	var changed int64
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE exams SET status='closed'
			WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL AND status='published'`, id, u.TenantID)
		if err != nil {
			return err
		}
		changed, err = res.RowsAffected()
		return err
	})
	if err != nil {
		a.Log.Error("Failed to close exam", "err", err, "exam_id", id)
		a.fail(w, r, http.StatusInternalServerError, "بستن آزمون ناموفق بود.")
		return
	}
	if changed == 0 {
		a.fail(w, r, http.StatusConflict, "فقط آزمون منتشرشده را می‌توان بست.")
		return
	}
	a.logAudit(r.Context(), u, "exam.close", "exam", id)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?ok=closed", id), http.StatusSeeOther)
}

// Reopen آزمون بسته‌شده را با رعایت زمان‌بندی و سهمیه دوباره منتشر می‌کند.
func (a *App) Reopen(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "بازکردن دوبارهٔ آزمون", u.CanOperate()) {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "آزمون یافت نشد.")
		return
	}
	lim, err := a.LimitsOf(r.Context(), u.TenantID)
	if err != nil {
		a.fail(w, r, http.StatusInternalServerError, "خواندن محدودیت‌های حساب ناموفق بود.")
		return
	}
	if !lim.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "وضعیت حساب اجازهٔ بازکردن آزمون را نمی‌دهد.")
		return
	}
	var problems []string
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var status string
		var ends time.Time
		if err := tx.QueryRowContext(ctx, `SELECT status, ends_at FROM exams
			WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, u.TenantID).Scan(&status, &ends); err != nil {
			return err
		}
		if status != "closed" {
			problems = append(problems, "فقط آزمون بسته‌شده را می‌توان دوباره باز کرد.")
			return nil
		}
		if !ends.After(time.Now().UTC()) {
			problems = append(problems, "زمان پایان آزمون گذشته است؛ ابتدا زمان‌بندی را اصلاح کنید.")
			return nil
		}
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM exams
			WHERE tenant_id=$1 AND status='published' AND deleted_at IS NULL`, u.TenantID).Scan(&active); err != nil {
			return err
		}
		if lim.MaxActiveExams > 0 && active >= lim.MaxActiveExams {
			problems = append(problems, fmt.Sprintf("سقف آزمون فعال پلن پر شده است (%d از %d). یک آزمون را ببند یا پلن را ارتقا بده.", active, lim.MaxActiveExams))
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE exams SET status='published'
			WHERE id=$1 AND tenant_id=$2 AND status='closed'`, id, u.TenantID)
		return err
	})
	if err != nil {
		a.Log.Error("Failed to reopen exam", "err", err, "exam_id", id)
		a.fail(w, r, http.StatusInternalServerError, "بازکردن آزمون ناموفق بود یا آزمون یافت نشد.")
		return
	}
	if len(problems) > 0 {
		a.fail(w, r, http.StatusUnprocessableEntity, strings.Join(problems, " "))
		return
	}
	a.logAudit(r.Context(), u, "exam.reopen", "exam", id)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?ok=reopened", id), http.StatusSeeOther)
}

// DeleteExam حذف نرم.
func (a *App) DeleteExam(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "حذف آزمون", u.CanOperate()) {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, err := a.LimitsOf(ctx, u.TenantID)
	if err != nil {
		a.fail(w, r, http.StatusInternalServerError, "خواندن محدودیت‌های حساب ناموفق بود.")
		return
	}
	if !lim.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "وضعیت حساب اجازهٔ حذف آزمون را نمی‌دهد.")
		return
	}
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
	ID                                               int64
	CanGrade                                         bool
	Name                                             string
	Score                                            string
	ScoreProvisional                                 bool
	Status                                           string
	StartedAt                                        string
	Submitted                                        string
	TabSwitch                                        int
	IP, RelatedNames, TerminationReason, MonitorMode string
	RelatedCount                                     int
}

type resultsData struct {
	Exam                    ExamRow
	Search, Sort, Status    string
	List                    listPageInfo
	Rows                    []resultRow
	Count                   int
	Average                 string
	Max                     string
	Min                     string
	Pending                 int
	CanExport               bool
	UpdatedISO, UpdatedText string
}

// Results نتایج آزمون.
func (a *App) Results(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	filter := parseResultsFilter(r.URL.Query())
	d := resultsData{CanExport: lim.CanExport, Search: filter.Search, Sort: filter.Sort, Status: filter.Status}
	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		if e := tx.QueryRowContext(ctx,
			`SELECT id, title, unique_code, status FROM exams
			  WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`, id, u.TenantID).
			Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status); e != nil {
			return e
		}
		// Global statistics deliberately ignore list filters and pagination.
		var avg, maxScore, minScore sql.NullFloat64
		e := tx.QueryRowContext(ctx, `SELECT count(*),
			count(*) FILTER (WHERE status='pending_manual'),
			avg(score) FILTER (WHERE status IN ('graded','auto_graded')),
			max(score) FILTER (WHERE status IN ('graded','auto_graded')),
			min(score) FILTER (WHERE status IN ('graded','auto_graded'))
			FROM attempts WHERE tenant_id=$1 AND exam_id=$2 AND deleted_at IS NULL`, u.TenantID, id).
			Scan(&d.Count, &d.Pending, &avg, &maxScore, &minScore)
		if e != nil {
			return e
		}
		if avg.Valid {
			d.Average = strconv.FormatFloat(avg.Float64, 'f', 2, 64)
		}
		if maxScore.Valid {
			d.Max = strconv.FormatFloat(maxScore.Float64, 'f', 2, 64)
		}
		if minScore.Valid {
			d.Min = strconv.FormatFloat(minScore.Float64, 'f', 2, 64)
		}

		where := ` FROM attempts a WHERE a.tenant_id=$1 AND a.exam_id=$2 AND a.deleted_at IS NULL
			AND ($3='' OR lower(translate(a.participant_name,'۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩يك','01234567890123456789یک')) LIKE '%' || $3 || '%' ESCAPE '\')
			AND ($4='' OR a.status=$4 OR ($4='graded' AND a.status='auto_graded'))`
		search := escapeListSearch(filter.Search)
		var total int
		if e = tx.QueryRowContext(ctx, `SELECT count(*)`+where, u.TenantID, id, search, filter.Status).Scan(&total); e != nil {
			return e
		}
		d.List = makeListPage(total, filter.Page, func(page int) string {
			f := filter
			f.Page = page
			return resultsListURL(id, f)
		})
		clear := filter
		clear.Search = ""
		clear.Page = 1
		d.List.Clear = resultsListURL(id, clear)
		order := `a.created_at ASC,a.id ASC`
		if filter.Sort == "newest" {
			order = `a.created_at DESC,a.id DESC`
		}
		if filter.Sort == "name" {
			order = `lower(translate(a.participant_name,'۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩يك','01234567890123456789یک')) ASC,a.id ASC`
		}
		// Compare the IP captured at attempt start and approximate overlapping
		// attempt intervals. Only the 15 visible rows drive indexed lookups;
		// the related set is not limited by the current search or page.
		rows, e := tx.QueryContext(ctx, `WITH page AS (SELECT a.*`+where+` ORDER BY `+order+` LIMIT 15 OFFSET $5)
          SELECT a.id,a.participant_name,a.score,a.status,a.started_at,a.submitted_at,a.tab_switch_count,
                 COALESCE(host(a.ip),''),COALESCE(a.termination_reason,''), COALESCE(m.matches,0),COALESCE(m.names,''),a.monitor_mode
          FROM page a LEFT JOIN LATERAL (
            SELECT count(DISTINCT b.participant_identifier_norm) AS matches,
              string_agg(DISTINCT b.participant_name, '، ' ORDER BY b.participant_name) AS names
            FROM attempts b WHERE b.tenant_id=a.tenant_id AND b.exam_id=a.exam_id AND b.deleted_at IS NULL
              AND a.ip IS NOT NULL AND b.ip=a.ip AND b.id<>a.id AND b.participant_identifier_norm<>a.participant_identifier_norm
              AND b.started_at < LEAST(a.expires_at,COALESCE(a.submitted_at,statement_timestamp()))
              AND a.started_at < LEAST(b.expires_at,COALESCE(b.submitted_at,statement_timestamp()))
          ) m ON true ORDER BY `+order,
			u.TenantID, id, search, filter.Status, (d.List.Page-1)*15)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var rr resultRow
			var sc sql.NullFloat64
			var started time.Time
			var submitted sql.NullTime
			if e := rows.Scan(&rr.ID, &rr.Name, &sc, &rr.Status, &started, &submitted, &rr.TabSwitch, &rr.IP, &rr.TerminationReason, &rr.RelatedCount, &rr.RelatedNames, &rr.MonitorMode); e != nil {
				return e
			}
			rr.CanGrade = u.CanOperate() && lim.CanWrite() && (rr.Status == "pending_manual" || rr.Status == "graded" || rr.Status == "auto_graded")
			rr.Score, rr.ScoreProvisional = resultScoreDisplay(rr.Status, sc)
			rr.StartedAt, rr.Submitted = fmtLocal(started), resultSubmittedDisplay(rr.Status, submitted)
			switch rr.Status {
			case "pending_manual":
				rr.Status = "در انتظار تصحیح"
			case "graded", "auto_graded":
				rr.Status = "تصحیح‌شده"
			case "in_progress":
				rr.Status = "در حال آزمون"
			case "submitted":
				rr.Status = "ارسال‌شده"
			case "voided":
				rr.Status = "باطل"
			}
			d.Rows = append(d.Rows, rr)
		}
		return rows.Err()
	})
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	if err != nil {
		a.Log.Error("Failed to read results", "err", err)
		a.fail(w, r, 500, "خواندن نتایج ناموفق بود.")
		return
	}
	// A server timestamp accompanies only successfully retrieved data.
	updated := time.Now().In(tehran())
	d.UpdatedISO = updated.Format(time.RFC3339)
	d.UpdatedText = fmtLocal(updated) + fmt.Sprintf(":%02d", updated.Second())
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
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	ctx := r.Context()
	lim, _ := a.LimitsOf(ctx, u.TenantID)
	if !lim.CanExport {
		a.fail(w, r, http.StatusForbidden, "خروجی گرفتن در پلن فعلی فعال نیست.")
		return
	}
	var rows [][]string
	rows = append(rows, []string{"name", "score", "status", "started_at", "submitted_at", "tab_switches"})
	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		rs, e := tx.QueryContext(ctx, `
			SELECT participant_name, score, status, started_at, submitted_at, tab_switch_count
			  FROM attempts WHERE exam_id = $1 AND tenant_id = $2 AND deleted_at IS NULL ORDER BY created_at,id`, id, u.TenantID)
		if e != nil {
			return e
		}
		defer rs.Close()
		for rs.Next() {
			var name, status string
			var sc sql.NullFloat64
			var st time.Time
			var sub sql.NullTime
			var tabs int
			if e := rs.Scan(&name, &sc, &status, &st, &sub, &tabs); e != nil {
				return e
			}
			submitted := ""
			if sub.Valid {
				submitted = sub.Time.Format(time.RFC3339)
			}
			rows = append(rows, []string{csvSafeCell(name), resultScoreValue(sc), status,
				st.Format(time.RFC3339), submitted, strconv.Itoa(tabs)})
		}
		return rs.Err()
	})
	if err != nil {
		a.Log.Error("Failed to export results", "err", err)
		a.fail(w, r, http.StatusInternalServerError, "دریافت خروجی نتایج ناموفق بود.")
		return
	}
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
		a.fail(w, r, 500, "خواندن پلن ناموفق بود.")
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
		a.Log.Error("Failed to submit upgrade request", "err", err)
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
