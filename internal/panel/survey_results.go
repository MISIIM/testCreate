package panel

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type surveyResponse struct {
	Name, Mobile, Created string
	Answers               []string
}

func surveyDisplayAnswers(qs []surveyQuestion, raw []byte) ([]string, error) {
	var answers map[string][]string
	if err := json.Unmarshal(raw, &answers); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(qs))
	for _, q := range qs {
		var shown []string
		for _, v := range answers[strconv.FormatInt(q.ID, 10)] {
			if q.Choice() {
				if q.Type == "scale" && v == "na" {
					shown = append(shown, "تجربه ندارم / قابل ارزیابی نیست")
					continue
				}
				n, e := strconv.Atoi(v)
				if e == nil && n >= 0 && n < len(q.Options) {
					shown = append(shown, q.Options[n].Text)
				}
			} else {
				shown = append(shown, v)
			}
		}
		out = append(out, strings.Join(shown, "، "))
	}
	return out, nil
}
func (a *App) SurveyResults(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, false)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	eval, err := a.surveyIsEvaluation(r.Context(), u, id)
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	if eval {
		a.surveyEvaluationResults(w, r, u, id)
		return
	}
	d := surveyPage{Page: surveyPageNumber(r)}
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		d.Survey, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		if e != nil {
			return e
		}
		d.Questions, e = surveyQuestions(ctx, tx, d.Survey)
		if e != nil {
			return e
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id).Scan(&d.Total); e != nil {
			return e
		}
		d.Survey.ResponseCount = d.Total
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
		// Compute aggregate counts from the entire result set, not just this page.
		rows, e := tx.QueryContext(ctx, `SELECT answers FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2`, u.TenantID, id)
		if e != nil {
			return e
		}
		for rows.Next() {
			var raw []byte
			var answers map[string][]string
			if e = rows.Scan(&raw); e != nil {
				rows.Close()
				return e
			}
			if e = json.Unmarshal(raw, &answers); e != nil {
				rows.Close()
				return e
			}
			for i := range d.Questions {
				q := &d.Questions[i]
				if !q.Choice() {
					continue
				}
				values := answers[strconv.FormatInt(q.ID, 10)]
				if len(values) > 0 {
					q.Answered++
				}
				for _, v := range values {
					if q.Type == "scale" && v == "na" {
						q.Unavailable++
						continue
					}
					n, err := strconv.Atoi(v)
					if err == nil && n >= 0 && n < len(q.Options) {
						q.Options[n].Count++
						if q.Type == "scale" {
							q.ValidCount++
							q.ScoreSum += n + 1
						}
					}
				}
			}
		}
		if e = rows.Err(); e != nil {
			rows.Close()
			return e
		}
		rows.Close()
		for i := range d.Questions {
			q := &d.Questions[i]
			if q.ValidCount > 0 {
				q.Average = fmt.Sprintf("%.2f", float64(q.ScoreSum)/float64(q.ValidCount))
			}
			for j := range q.Options {
				if q.Answered > 0 {
					q.Options[j].Percent = fmt.Sprintf("%.1f", 100*float64(q.Options[j].Count)/float64(q.Answered))
				} else {
					q.Options[j].Percent = "0"
				}
			}
		}
		rows, e = tx.QueryContext(ctx, `SELECT respondent_name,respondent_mobile,answers,created_at FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2 ORDER BY id DESC LIMIT 15 OFFSET $3`, u.TenantID, id, (d.Page-1)*15)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var rr surveyResponse
			var raw []byte
			var created time.Time
			if e = rows.Scan(&rr.Name, &rr.Mobile, &raw, &created); e != nil {
				return e
			}
			rr.Created = fmtLocal(created)
			rr.Answers, e = surveyDisplayAnswers(d.Questions, raw)
			if e != nil {
				return e
			}
			d.Responses = append(d.Responses, rr)
		}
		return rows.Err()
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	a.render(w, r, "panel", "survey_results", "نتایج "+d.Survey.Title+" — OmegaForm", "", d)
}
func (a *App) ExportSurveyResults(w http.ResponseWriter, r *http.Request) {
	u := a.surveyUser(w, r, false)
	if u == nil {
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "نظرسنجی پیدا نشد.")
		return
	}
	eval, evalErr := a.surveyIsEvaluation(r.Context(), u, id)
	if evalErr != nil {
		a.surveyFail(w, r, evalErr)
		return
	}
	if eval {
		a.surveyEvaluationCSV(w, r, u, id)
		return
	}
	var s survey
	var qs []surveyQuestion
	// Check authorization and survey existence before sending any bytes.
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		s, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		if e != nil {
			return e
		}
		qs, e = surveyQuestions(ctx, tx, s)
		return e
	})
	if err != nil {
		a.surveyFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="survey-results.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xef\xbb\xbf"))
	cw := csv.NewWriter(w)
	header := []string{"نام", "شماره تماس"}
	for _, q := range qs {
		header = append(header, surveyCSVSafe(q.Body))
	}
	_ = cw.Write(header)
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, `SELECT respondent_name,respondent_mobile,answers FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2 ORDER BY id`, u.TenantID, id)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var name, mobile string
			var raw []byte
			if e = rows.Scan(&name, &mobile, &raw); e != nil {
				return e
			}
			values, e := surveyDisplayAnswers(qs, raw)
			if e != nil {
				return e
			}
			record := []string{surveyCSVSafe(name), surveyCSVSafe(mobile)}
			for _, v := range values {
				record = append(record, surveyCSVSafe(v))
			}
			if e = cw.Write(record); e != nil {
				return e
			}
		}
		return rows.Err()
	})
	cw.Flush()
	if err != nil || cw.Error() != nil {
		a.Log.Error("Survey CSV export failed", "err", err)
	}
}

func surveyCSVSafe(s string) string {
	t := strings.TrimLeftFunc(s, unicode.IsSpace)
	if strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n") || (t != "" && strings.ContainsRune("=+-@", rune(t[0]))) {
		return "'" + s
	}
	return s
}
