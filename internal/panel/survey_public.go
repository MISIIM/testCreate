package panel

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/misiim/omegaform/internal/db"
)

func (a *App) surveyResolve(ctx context.Context, code string) (survey, error) {
	var s survey
	// Codes are generated as 24-byte URL-safe random capabilities.
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || len(raw) != 24 {
		return s, sql.ErrNoRows
	}
	err = a.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT survey_id,tenant_id FROM survey_public_index WHERE code=$1`, code).Scan(&s.ID, &s.TenantID)
	})
	if err != nil {
		return s, err
	}
	err = a.DB.InScope(ctx, db.Scope{TenantID: s.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		var e error
		s, e = surveyLoad(ctx, tx, s.ID, s.TenantID, false)
		return e
	})
	return s, err
}
func surveyIsOpen(s survey, now time.Time) bool {
	return s.Status == "published" && (!s.Starts.Valid || !now.Before(s.Starts.Time)) && (!s.Ends.Valid || now.Before(s.Ends.Time))
}
func surveyCookieName(code string) string { return "sv_" + code }
func surveyCookieValid(s string) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) == 24
}
func (a *App) surveyCookie(w http.ResponseWriter, r *http.Request, s survey) string {
	if c, err := r.Cookie(surveyCookieName(s.Code)); err == nil && surveyCookieValid(c.Value) {
		return c.Value
	}
	value, err := surveyCode()
	if err != nil {
		return ""
	}
	secure := a.Auth != nil && a.Auth.Secure
	http.SetCookie(w, &http.Cookie{Name: surveyCookieName(s.Code), Value: value, Path: "/s/" + s.Code, MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	return value
}
func surveyNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
}
func (a *App) SurveyPublic(w http.ResponseWriter, r *http.Request) {
	surveyNoStore(w)
	s, err := a.surveyResolve(r.Context(), r.PathValue("code"))
	if err != nil {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	d := surveyPage{Survey: s, Done: r.URL.Query().Get("done") == "1"}
	limits, limitErr := a.LimitsOf(r.Context(), s.TenantID)
	if limitErr != nil {
		a.surveyFail(w, r, limitErr)
		return
	}
	if (!surveyIsOpen(s, time.Now()) || !limits.CanWrite()) && !d.Done {
		d.Error = "این نظرسنجی در حال حاضر برای پاسخ‌گویی باز نیست."
	} else if !d.Done {
		a.surveyCookie(w, r, s)
		err = a.DB.InScope(r.Context(), db.Scope{TenantID: s.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
			var e error
			d.Questions, e = surveyQuestions(ctx, tx, s)
			return e
		})
		if err != nil {
			a.surveyFail(w, r, err)
			return
		}
		surveyPreparePage(&d, r.URL.Query())
	}
	a.render(w, r, "layout", "survey_public", s.Title+" — OmegaForm", "", d)
}
func (a *App) SurveyPreview(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, false)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	d := surveyPage{Preview: true}
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		d.Survey, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		if e != nil {
			return e
		}
		d.Questions, e = surveyQuestions(ctx, tx, d.Survey)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	surveyNoStore(w)
	surveyPreparePage(&d, r.URL.Query())
	a.render(w, r, "layout", "survey_public", d.Survey.Title+" — پیش‌نمایش", "", d)
}
func validateSurveyAnswers(qs []surveyQuestion, values url.Values) (map[string][]string, bool) {
	result := make(map[string][]string, len(qs))
	valid := true
	for i := range qs {
		q := &qs[i]
		key := strconv.FormatInt(q.ID, 10)
		items := values["q_"+key]
		q.Error = ""
		if q.Choice() {
			seen := map[string]bool{}
			for _, item := range items {
				if q.Type == "scale" && item == "na" && !seen[item] {
					seen[item] = true
					q.NotApplicable = true
					result[key] = append(result[key], item)
					continue
				}
				n, err := strconv.Atoi(item)
				if err != nil || n < 0 || n >= len(q.Options) || strconv.Itoa(n) != item || seen[item] {
					q.Error = "گزینه انتخاب‌شده معتبر نیست."
					valid = false
					continue
				}
				seen[item] = true
				q.Options[n].Selected = true
				result[key] = append(result[key], item)
			}
			if (q.Required && len(result[key]) == 0) || ((q.Type == "single_choice" || q.Type == "scale") && len(result[key]) > 1) {
				q.Error = "تعداد گزینه‌های انتخاب‌شده معتبر نیست."
				valid = false
			}
		} else {
			value := ""
			if len(items) > 0 {
				value = strings.TrimSpace(items[0])
			}
			q.Value = value
			limit := 200
			if q.Long() {
				limit = 5000
			}
			if len(items) > 1 || utf8.RuneCountInString(value) > limit || (q.Required && value == "") {
				q.Error = fmt.Sprintf("پاسخ لازم است یا از سقف %d نویسه بیشتر است.", limit)
				valid = false
			}
			if value != "" {
				result[key] = []string{value}
			}
		}
	}
	return result, valid
}

var errSurveyClosed = errors.New("survey closed")
var errSurveyOutdated = errors.New("survey structure changed")
var errSurveyDuplicate = errors.New("browser duplicate")
var errSurveyCapacity = errors.New("survey capacity")

func (a *App) SubmitSurvey(w http.ResponseWriter, r *http.Request) {
	surveyNoStore(w)
	s, err := a.surveyResolve(r.Context(), r.PathValue("code"))
	if err != nil {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	c, err := r.Cookie(surveyCookieName(s.Code))
	if err != nil || !surveyCookieValid(c.Value) {
		a.fail(w, r, 400, "برای ارسال پاسخ، صفحه نظرسنجی را دوباره باز کنید و کوکی‌ها را فعال نگه دارید.")
		return
	}
	if err = r.ParseForm(); err != nil {
		a.fail(w, r, 400, "داده‌های فرم معتبر نیست.")
		return
	}
	d := surveyPage{Survey: s, Name: strings.TrimSpace(r.FormValue("name")), Mobile: strings.TrimSpace(r.FormValue("mobile"))}
	marker := sha256.Sum256([]byte(c.Value))
	var responseErr error
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: s.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		locked, e := surveyLoad(ctx, tx, s.ID, s.TenantID, true)
		if e != nil {
			return e
		}
		d.Survey = locked
		if (len(locked.Items) > 0 || r.FormValue("structure_version") != "") && r.FormValue("structure_version") != strconv.FormatInt(locked.StructureVersion, 10) {
			responseErr = errSurveyOutdated
			return nil
		}
		if !surveyIsOpen(locked, time.Now()) {
			responseErr = errSurveyClosed
			return nil
		}
		d.Questions, e = surveyQuestions(ctx, tx, locked)
		if e != nil {
			return e
		}
		if len(d.Questions) == 0 {
			responseErr = errSurveyClosed
			return nil
		}
		var answers map[string][]string
		var itemAnswers map[string]map[string][]string
		var valid bool
		answers, itemAnswers, valid = surveyValidateAll(&d, r.Form)
		if locked.Identified && (d.Name == "" || utf8.RuneCountInString(d.Name) > 120 || utf8.RuneCountInString(d.Mobile) > 40) {
			valid = false
			d.Error = "نام را وارد کنید؛ نام حداکثر ۱۲۰ و شماره تماس حداکثر ۴۰ نویسه است."
		}
		if !locked.Identified {
			d.Name = ""
			d.Mobile = ""
		}
		if !valid {
			if d.Error == "" {
				d.Error = "پاسخ‌های مشخص‌شده را بررسی کنید."
			}
			return nil
		}
		var limit, total int
		var state string
		if e = tx.QueryRowContext(ctx, `SELECT p.survey_max_responses,v.state FROM v_tenant_effective_plan v JOIN plans p ON p.code=CASE WHEN v.state='free' AND v.plan_code='trial' THEN 'free' ELSE v.plan_code END WHERE v.tenant_id=$1`, s.TenantID).Scan(&limit, &state); e != nil {
			return e
		}
		if state == "suspended" || state == "read_only" {
			responseErr = errSurveyClosed
			return nil
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, s.TenantID, s.ID).Scan(&total); e != nil {
			return e
		}
		if limit <= 0 || total >= limit {
			responseErr = errSurveyCapacity
			return nil
		}
		var markerExists bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM survey_browser_markers WHERE tenant_id=$1 AND survey_id=$2 AND marker=$3)`, s.TenantID, s.ID, marker[:]).Scan(&markerExists); e != nil {
			return e
		}
		if markerExists && !locked.AllowRepeat {
			responseErr = errSurveyDuplicate
			return nil
		}
		raw, e := json.Marshal(answers)
		if e != nil {
			return e
		}
		rawItems, e := json.Marshal(itemAnswers)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO survey_responses(tenant_id,survey_id,respondent_name,respondent_mobile,answers,item_answers) VALUES($1,$2,$3,$4,$5::jsonb,$6::jsonb)`, s.TenantID, s.ID, d.Name, d.Mobile, string(raw), string(rawItems)); e != nil {
			return e
		}
		if !locked.AllowRepeat {
			_, e = tx.ExecContext(ctx, `INSERT INTO survey_browser_markers(tenant_id,survey_id,marker) VALUES($1,$2,$3)`, s.TenantID, s.ID, marker[:])
		}
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	switch responseErr {
	case errSurveyOutdated:
		d.Error = "ساختار نظرسنجی تغییر کرده است؛ لطفاً صفحه را دوباره باز و پاسخ‌ها را مجدداً وارد کنید."
		d.Questions = nil
		d.Items = nil
	case errSurveyClosed:
		d.Error = "این نظرسنجی دیگر باز نیست."
		d.Questions = nil
		d.Items = nil
	case errSurveyDuplicate:
		d.Error = "این مرورگر قبلاً پاسخی ثبت کرده است. محدودیت مرورگر، شناسایی قطعی افراد نیست."
		d.Questions = nil
		d.Items = nil
	case errSurveyCapacity:
		d.Error = "ظرفیت پاسخ‌های این نظرسنجی تکمیل شده است."
		d.Questions = nil
		d.Items = nil
	}
	if d.Error != "" {
		a.render(w, r, "layout", "survey_public", s.Title+" — OmegaForm", "", d)
		return
	}
	http.Redirect(w, r, "/s/"+s.Code+"?done=1", http.StatusSeeOther)
}
