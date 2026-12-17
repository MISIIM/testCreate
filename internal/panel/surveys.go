package panel

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

const surveyMaxQuestions = 50
const surveyMaxOptions = 10

type survey struct {
	ID, TenantID                     int64
	Code, Title, Description, Status string
	Identified                       bool
	Starts, Ends                     sql.NullTime
	QuestionCount, ResponseCount     int
}
type surveyOption struct {
	Text, Value string
	Selected    bool
	Count       int
	Percent     string
}
type surveyQuestion struct {
	ID                       int64
	Answered                 int
	Body, Type, Value, Error string
	Required                 bool
	Options                  []surveyOption
}

func (q surveyQuestion) Choice() bool { return q.Type == "single_choice" || q.Type == "multi_choice" }
func (q surveyQuestion) Long() bool   { return q.Type == "long_text" }
func (q surveyQuestion) TypeLabel() string {
	switch q.Type {
	case "single_choice":
		return "تک‌گزینه‌ای"
	case "multi_choice":
		return "چندگزینه‌ای"
	case "short_text":
		return "پاسخ کوتاه"
	case "long_text":
		return "پاسخ بلند"
	}
	return "نامشخص"
}
func (s survey) StartLabel() string {
	if s.Starts.Valid {
		return fmtLocal(s.Starts.Time)
	}
	return "بدون زمان شروع"
}
func (s survey) EndLabel() string {
	if s.Ends.Valid {
		return fmtLocal(s.Ends.Time)
	}
	return "بدون زمان پایان"
}
func (s survey) StatusLabel() string {
	switch s.Status {
	case "draft":
		return "پیش‌نویس"
	case "published":
		return "منتشرشده"
	case "closed":
		return "بسته‌شده"
	}
	return s.Status
}

type surveyPage struct {
	Survey                                                                   survey
	Questions                                                                []surveyQuestion
	Surveys                                                                  []survey
	Responses                                                                []surveyResponse
	Error, Notice, Title, Description, Starts, Ends, FormType, Options, Body string
	Name, Mobile                                                             string
	Required, Identified, Preview, Done, CanEdit                             bool
	Link                                                                     string
	Page, Prev, Next, Total, MaxActive, MaxResponses                         int
}

func surveyCode() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func surveyScope(u *auth.User) db.Scope { return db.Scope{TenantID: u.TenantID, UserID: u.ID} }
func (a *App) surveyUser(w http.ResponseWriter, r *http.Request, write bool) *auth.User {
	u := a.need(w, r)
	if u == nil || !a.requireRole(w, r, "مدیریت نظرسنجی", u.CanOperate()) {
		return nil
	}
	if write {
		l, err := a.LimitsOf(r.Context(), u.TenantID)
		if err != nil || !l.CanWrite() {
			a.fail(w, r, http.StatusForbidden, "حساب اجازه تغییر نظرسنجی را ندارد.")
			return nil
		}
	}
	return u
}
func (a *App) surveyQuota(ctx context.Context, u *auth.User) (int, int, error) {
	l, err := a.LimitsOf(ctx, u.TenantID)
	if err != nil {
		return 0, 0, err
	}
	var active, responses int
	err = a.DB.InScope(ctx, surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT survey_max_active,survey_max_responses FROM plans WHERE code=$1`, l.PlanCode).Scan(&active, &responses)
	})
	return active, responses, err
}
func surveyLoad(ctx context.Context, tx *sql.Tx, id, tenant int64, lock bool) (survey, error) {
	s := survey{}
	query := `SELECT id,tenant_id,code,title,description,status,identified,starts_at,ends_at FROM surveys WHERE id=$1 AND tenant_id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	err := tx.QueryRowContext(ctx, query, id, tenant).Scan(&s.ID, &s.TenantID, &s.Code, &s.Title, &s.Description, &s.Status, &s.Identified, &s.Starts, &s.Ends)
	return s, err
}
func surveyQuestions(ctx context.Context, tx *sql.Tx, s survey) ([]surveyQuestion, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,body,type,required,options FROM survey_questions WHERE tenant_id=$1 AND survey_id=$2 ORDER BY sort_order,id`, s.TenantID, s.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []surveyQuestion
	for rows.Next() {
		var q surveyQuestion
		var raw []byte
		if err = rows.Scan(&q.ID, &q.Body, &q.Type, &q.Required, &raw); err != nil {
			return nil, err
		}
		var options []string
		if err = json.Unmarshal(raw, &options); err != nil {
			return nil, err
		}
		for i, o := range options {
			q.Options = append(q.Options, surveyOption{Text: o, Value: strconv.Itoa(i)})
		}
		out = append(out, q)
	}
	return out, rows.Err()
}
func (a *App) surveyFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	a.Log.Error("Survey operation failed", "err", err)
	a.fail(w, r, 500, "عملیات نظرسنجی ناموفق بود.")
}
func surveyPageNumber(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if n < 1 {
		return 1
	}
	if n > 100000 {
		return 100000
	}
	return n
}
func (a *App) Surveys(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, false)
	if u == nil {
		return
	}
	d := surveyPage{Page: surveyPageNumber(r)}
	var err error
	d.MaxActive, d.MaxResponses, err = a.surveyQuota(r.Context(), u)
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM surveys WHERE tenant_id=$1`, u.TenantID).Scan(&d.Total); err != nil {
			return err
		}
		if d.Page > 1 && (d.Page-1)*15 >= d.Total {
			d.Page = (d.Total + 14) / 15
			if d.Page < 1 {
				d.Page = 1
			}
		}
		if d.Page > 1 {
			d.Prev = d.Page - 1
		}
		if d.Page*15 < d.Total {
			d.Next = d.Page + 1
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,title,status,identified,(SELECT count(*) FROM survey_questions q WHERE q.tenant_id=s.tenant_id AND q.survey_id=s.id),(SELECT count(*) FROM survey_responses r WHERE r.tenant_id=s.tenant_id AND r.survey_id=s.id) FROM surveys s WHERE tenant_id=$1 ORDER BY id DESC LIMIT 15 OFFSET $2`, u.TenantID, (d.Page-1)*15)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s survey
			if err := rows.Scan(&s.ID, &s.Title, &s.Status, &s.Identified, &s.QuestionCount, &s.ResponseCount); err != nil {
				return err
			}
			d.Surveys = append(d.Surveys, s)
		}
		return rows.Err()
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	a.render(w, r, "panel", "surveys", "نظرسنجی‌ها — OmegaForm", "ساخت و مدیریت نظرسنجی‌ها", d)
}
func (a *App) NewSurvey(w http.ResponseWriter, r *http.Request) {
	if a.surveyUser(w, r, true) == nil {
		return
	}
	a.render(w, r, "panel", "survey_new", "نظرسنجی جدید — OmegaForm", "", surveyPage{})
}
func parseSurveyTime(value string) (any, error) {
	if value == "" {
		return nil, nil
	}
	t, err := parseLocal(value)
	if err != nil {
		return nil, err
	}
	return t, nil
}
func (a *App) CreateSurvey(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	d := surveyPage{Title: strings.TrimSpace(r.FormValue("title")), Description: strings.TrimSpace(r.FormValue("description")), Identified: r.FormValue("identity") == "identified", Starts: r.FormValue("starts"), Ends: r.FormValue("ends")}
	start, se := parseSurveyTime(d.Starts)
	end, ee := parseSurveyTime(d.Ends)
	if d.Title == "" || utf8.RuneCountInString(d.Title) > 200 || utf8.RuneCountInString(d.Description) > 4000 {
		d.Error = "عنوان را وارد کنید (حداکثر ۲۰۰ نویسه)؛ توضیح حداکثر ۴۰۰۰ نویسه است."
	} else if se != nil || ee != nil {
		d.Error = "زمان شروع یا پایان معتبر نیست."
	} else if start != nil && end != nil && !end.(time.Time).After(start.(time.Time)) {
		d.Error = "زمان پایان باید بعد از شروع باشد."
	} else if r.FormValue("identity") != "anonymous" && r.FormValue("identity") != "identified" {
		d.Error = "نوع هویت پاسخ‌دهنده معتبر نیست."
	}
	if d.Error != "" {
		a.render(w, r, "panel", "survey_new", "نظرسنجی جدید — OmegaForm", "", d)
		return
	}
	code, err := surveyCode()
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	var id int64
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		if e := tx.QueryRowContext(ctx, `INSERT INTO surveys(tenant_id,code,title,description,identified,starts_at,ends_at) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, u.TenantID, code, d.Title, d.Description, d.Identified, start, end).Scan(&id); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `INSERT INTO survey_public_index(code,survey_id,tenant_id) VALUES($1,$2,$3)`, code, id, u.TenantID)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d", id), http.StatusSeeOther)
}
func (a *App) SurveyDetail(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, false)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	d := surveyPage{}
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		d.Survey, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		if e != nil {
			return e
		}
		d.Questions, e = surveyQuestions(ctx, tx, d.Survey)
		if e != nil {
			return e
		}
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&d.Survey.ResponseCount)
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	l, err := a.LimitsOf(r.Context(), u.TenantID)
	d.CanEdit = err == nil && l.CanWrite() && d.Survey.ResponseCount == 0
	d.Link = strings.TrimRight(a.BaseURL, "/") + "/s/" + d.Survey.Code
	switch r.URL.Query().Get("msg") {
	case "locked":
		d.Error = "پس از ثبت اولین پاسخ، سؤال‌ها قابل تغییر نیستند."
	case "limit":
		d.Error = "سقف نظرسنجی فعال پلن تکمیل است، زمان پایان گذشته یا نظرسنجی سؤال ندارد."
	case "saved":
		d.Notice = "تغییرات ذخیره شد."
	case "last":
		d.Error = "برای حذف آخرین سؤال، ابتدا نظرسنجی را ببندید."
	}
	a.render(w, r, "panel", "survey_detail", d.Survey.Title+" — OmegaForm", "مدیریت نظرسنجی", d)
}
func (a *App) SurveyQuestionForm(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	var s survey
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		s, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	a.render(w, r, "panel", "survey_question_new", "افزودن سؤال — OmegaForm", "", surveyPage{Survey: s, FormType: "single_choice"})
}
func (a *App) CreateSurveyQuestion(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	d := surveyPage{Body: strings.TrimSpace(r.FormValue("body")), FormType: r.FormValue("type"), Options: r.FormValue("options"), Required: r.FormValue("required") == "on"}
	var opts []string
	for _, o := range strings.Split(strings.ReplaceAll(d.Options, "\r\n", "\n"), "\n") {
		o = strings.TrimSpace(o)
		if o != "" {
			opts = append(opts, o)
		}
	}
	switch {
	case d.Body == "" || utf8.RuneCountInString(d.Body) > 2000:
		d.Error = "متن سؤال باید بین ۱ تا ۲۰۰۰ نویسه باشد."
	case d.FormType != "single_choice" && d.FormType != "multi_choice" && d.FormType != "short_text" && d.FormType != "long_text":
		d.Error = "نوع سؤال معتبر نیست."
	case (d.FormType == "single_choice" || d.FormType == "multi_choice") && (len(opts) < 2 || len(opts) > surveyMaxOptions):
		d.Error = "برای سؤال گزینه‌ای ۲ تا ۱۰ گزینه بنویسید."
	}
	for _, o := range opts {
		if utf8.RuneCountInString(o) > 200 {
			d.Error = "هر گزینه حداکثر ۲۰۰ نویسه است."
		}
	}
	if d.FormType == "short_text" || d.FormType == "long_text" {
		opts = []string{}
	}
	var exists int
	var locked bool
	var raw []byte
	if d.Error == "" {
		raw, _ = json.Marshal(opts)
		err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
			var e error
			d.Survey, e = surveyLoad(ctx, tx, id, u.TenantID, true)
			if e != nil {
				return e
			}
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&exists); e != nil {
				return e
			}
			if exists > 0 {
				locked = true
				return nil
			}
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_questions WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&exists); e != nil {
				return e
			}
			if exists >= surveyMaxQuestions {
				d.Error = "حداکثر ۵۰ سؤال مجاز است."
				return nil
			}
			_, e = tx.ExecContext(ctx, `INSERT INTO survey_questions(tenant_id,survey_id,body,type,required,options,sort_order) VALUES($1,$2,$3,$4,$5,$6::jsonb,$7)`, u.TenantID, id, d.Body, d.FormType, d.Required, string(raw), exists+1)
			return e
		})
		if err != nil {
			a.surveyFail(w, r, err)
			return
		}
	}
	if locked {
		d.Error = "پس از ثبت اولین پاسخ، سؤال‌ها قابل تغییر نیستند."
	}
	if d.Error != "" {
		if r.Header.Get("X-Survey-Dialog") == "1" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": d.Error})
			return
		}
		if d.Survey.ID == 0 {
			d.Survey.ID = id
		}
		a.render(w, r, "panel", "survey_question_new", "افزودن سؤال — OmegaForm", "", d)
		return
	}
	if r.Header.Get("X-Survey-Dialog") == "1" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]bool{"created": true})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d?msg=saved", id), http.StatusSeeOther)
}
func (a *App) DeleteSurveyQuestion(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	qid, ok2 := pathID(r, "question")
	if !ok || !ok2 {
		a.fail(w, r, 404, "سؤال پیدا نشد.")
		return
	}
	locked, last := false, false
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		s, e := surveyLoad(ctx, tx, id, u.TenantID, true)
		if e != nil {
			return e
		}
		var n int
		if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&n); e != nil {
			return e
		}
		if n > 0 {
			locked = true
			return nil
		}
		if s.Status == "published" {
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_questions WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&n); e != nil {
				return e
			}
			if n <= 1 {
				last = true
				return nil
			}
		}
		_, e = tx.ExecContext(ctx, `DELETE FROM survey_questions WHERE id=$1 AND tenant_id=$2 AND survey_id=$3`, qid, u.TenantID, id)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	msg := "saved"
	if locked {
		msg = "locked"
	}
	if last {
		msg = "last"
	}
	http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d?msg=%s", id, msg), http.StatusSeeOther)
}
func (a *App) SurveyStatus(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	action := r.FormValue("action")
	if action != "publish" && action != "close" {
		a.fail(w, r, 400, "عملیات معتبر نیست.")
		return
	}
	maxActive, _, err := a.surveyQuota(r.Context(), u)
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	limited := false
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		// Serialize quota checks across surveys within a workspace.
		if _, e := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('survey-active'),hashtext($1))`, strconv.FormatInt(u.TenantID, 10)); e != nil {
			return e
		}
		s, e := surveyLoad(ctx, tx, id, u.TenantID, true)
		if e != nil {
			return e
		}
		if action == "close" {
			_, e = tx.ExecContext(ctx, `UPDATE surveys SET status='closed' WHERE id=$1 AND tenant_id=$2 AND status='published'`, id, u.TenantID)
			return e
		}
		var n, qs int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM surveys WHERE tenant_id=$1 AND status='published' AND id<>$2 AND (ends_at IS NULL OR ends_at>now())`, u.TenantID, id).Scan(&n); e != nil {
			return e
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_questions WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&qs); e != nil {
			return e
		}
		if maxActive <= 0 || n >= maxActive || qs == 0 || (s.Ends.Valid && !s.Ends.Time.After(time.Now())) {
			limited = true
			return nil
		}
		_, e = tx.ExecContext(ctx, `UPDATE surveys SET status='published' WHERE id=$1 AND tenant_id=$2`, id, u.TenantID)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	msg := "saved"
	if limited {
		msg = "limit"
	}
	http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d?msg=%s", id, msg), http.StatusSeeOther)
}

// Delete is a separate confirmation page so the destructive warning also works without JavaScript.
func (a *App) DeleteSurveyForm(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	d := surveyPage{}
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		d.Survey, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		if e != nil {
			return e
		}
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&d.Survey.ResponseCount)
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	a.render(w, r, "panel", "survey_delete", "حذف نظرسنجی — OmegaForm", "", d)
}
func (a *App) DeleteSurvey(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	if r.FormValue("confirm") != "yes" {
		a.fail(w, r, http.StatusBadRequest, "حذف باید تأیید شود.")
		return
	}
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		if _, e := surveyLoad(ctx, tx, id, u.TenantID, true); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `DELETE FROM surveys WHERE id=$1 AND tenant_id=$2`, id, u.TenantID)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	http.Redirect(w, r, "/app/surveys", http.StatusSeeOther)
}
