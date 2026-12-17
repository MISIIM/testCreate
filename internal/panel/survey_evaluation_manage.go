package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

func (a *App) SurveyConfigure(w http.ResponseWriter, r *http.Request) {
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
	if d.Survey.ResponseCount > 0 {
		http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d?msg=locked", id), http.StatusSeeOther)
		return
	}
	d.ItemLabel = d.Survey.ItemLabel
	d.SelectionLimit = d.Survey.SelectionLimit
	d.AllowRepeat = d.Survey.AllowRepeat
	for _, it := range d.Survey.Items {
		if d.ItemText != "" {
			d.ItemText += "\n"
		}
		d.ItemText += it.Name
	}
	a.render(w, r, "panel", "survey_configure", "تنظیم موارد نظرسنجی — OmegaForm", "", d)
}
func (a *App) SaveSurveyConfiguration(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	d := surveyPage{ItemLabel: strings.TrimSpace(r.FormValue("item_label")), ItemText: r.FormValue("items"), AllowRepeat: r.FormValue("allow_repeat") == "on"}
	d.Survey.ID = id
	d.SelectionLimit, _ = strconv.Atoi(r.FormValue("selection_limit"))
	names, validation := parseSurveyItems(d.ItemLabel, d.ItemText)
	if validation != nil {
		d.Error = validation.Error()
	} else if d.SelectionLimit < 1 || d.SelectionLimit > 30 {
		d.Error = "سقف انتخاب باید بین ۱ تا ۳۰ باشد."
	}
	if d.Error == "" {
		raw, _ := json.Marshal(names)
		locked := false
		err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
			var e error
			d.Survey, e = surveyLoad(ctx, tx, id, u.TenantID, true)
			if e != nil {
				return e
			}
			var n int
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&n); e != nil {
				return e
			}
			if n > 0 {
				locked = true
				return nil
			}
			if len(names) == 0 {
				if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_questions WHERE tenant_id=$1 AND survey_id=$2 AND per_item`, u.TenantID, id).Scan(&n); e != nil {
					return e
				}
				if n > 0 {
					d.Error = "برای حذف فهرست، ابتدا سؤال‌های مربوط به هر مورد را حذف کنید."
					return nil
				}
			}
			_, e = tx.ExecContext(ctx, `UPDATE surveys SET item_label=$3,items=$4::jsonb,item_selection_limit=$5,allow_repeat=$6,structure_version=structure_version+1 WHERE tenant_id=$1 AND id=$2`, u.TenantID, id, d.ItemLabel, string(raw), d.SelectionLimit, d.AllowRepeat)
			return e
		})
		if err != nil {
			a.surveyFail(w, r, err)
			return
		}
		if locked {
			http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d?msg=locked", id), http.StatusSeeOther)
			return
		}
	}
	if d.Error != "" {
		a.render(w, r, "panel", "survey_configure", "تنظیم موارد نظرسنجی — OmegaForm", "", d)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d?msg=saved", id), http.StatusSeeOther)
}
func (a *App) CopySurvey(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, true)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	code, err := surveyCode()
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	var next int64
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		if _, e := surveyLoad(ctx, tx, id, u.TenantID, true); e != nil {
			return e
		}
		if e := tx.QueryRowContext(ctx, `INSERT INTO surveys(tenant_id,code,title,description,identified,item_label,items,item_selection_limit,allow_repeat) SELECT tenant_id,$3,CASE WHEN char_length(title)>190 THEN left(title,190)||' (کپی)' ELSE title||' (کپی)' END,description,identified,item_label,items,item_selection_limit,allow_repeat FROM surveys WHERE tenant_id=$1 AND id=$2 RETURNING id`, u.TenantID, id, code).Scan(&next); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, `INSERT INTO survey_public_index(code,survey_id,tenant_id) VALUES($1,$2,$3)`, code, next, u.TenantID); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `INSERT INTO survey_questions(tenant_id,survey_id,body,type,required,options,sort_order,per_item) SELECT tenant_id,$3,body,type,required,options,sort_order,per_item FROM survey_questions WHERE tenant_id=$1 AND survey_id=$2 ORDER BY sort_order,id`, u.TenantID, id, next)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/app/surveys/%d?msg=copied", next), http.StatusSeeOther)
}
