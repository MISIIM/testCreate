package panel

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/misiim/omegaform/internal/auth"
)

type evaluationOption struct {
	Text    string
	Count   int
	Percent string
}
type evaluationQuestion struct {
	ID                           int64
	Body, Type, Average          string
	Answered, Valid, Unavailable int
	Options                      []evaluationOption
}
type evaluationItem struct {
	Index, Responses int
	Name, Link       string
	Questions        []evaluationQuestion
}
type evaluationFilter struct {
	Value, Label string
	Selected     bool
}
type evaluationReport struct {
	Survey                      survey
	Items                       []evaluationItem
	Selected                    evaluationItem
	Rows                        []surveyResponse
	General                     []evaluationQuestion
	Responses                   int
	Filters                     []evaluationFilter
	Filter, FilterLabel         string
	Page, Prev, Next, Total     int
	EvaluatedItems, Evaluations int
	Comparison                  surveyComparison
	PrevURL, NextURL            string
}

func (a *App) surveyIsEvaluation(ctx context.Context, u *auth.User, id int64) (bool, error) {
	var yes bool
	err := a.DB.InScope(ctx, surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT jsonb_array_length(items)>0 FROM surveys WHERE id=$1 AND tenant_id=$2`, id, u.TenantID).Scan(&yes)
	})
	return yes, err
}
func surveyFilterOptions(qs []surveyQuestion, selected string) ([]evaluationFilter, string, string) {
	var filters []evaluationFilter
	var qid, option string
	for _, q := range qs {
		if q.PerItem || !q.Choice() {
			continue
		}
		for _, o := range q.Options {
			value := strconv.FormatInt(q.ID, 10) + ":" + o.Value
			f := evaluationFilter{Value: value, Label: q.Body + " — " + o.Text, Selected: value == selected}
			filters = append(filters, f)
			if f.Selected {
				qid = strconv.FormatInt(q.ID, 10)
				option = o.Value
			}
		}
		if q.Type == "scale" {
			value := strconv.FormatInt(q.ID, 10) + ":na"
			f := evaluationFilter{Value: value, Label: q.Body + " — تجربه ندارم", Selected: value == selected}
			filters = append(filters, f)
			if f.Selected {
				qid = strconv.FormatInt(q.ID, 10)
				option = "na"
			}
		}
	}
	return filters, qid, option
}
func (a *App) surveyEvaluationResults(w http.ResponseWriter, r *http.Request, u *auth.User, id int64) {
	d := evaluationReport{Page: surveyPageNumber(r), Filter: r.URL.Query().Get("filter")}
	var perQuestions []surveyQuestion
	itemIndex, err := strconv.Atoi(r.URL.Query().Get("item"))
	if err != nil {
		itemIndex = 0
	}
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		d.Survey, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		if e != nil {
			return e
		}
		if itemIndex < 0 || itemIndex >= len(d.Survey.Items) {
			return sql.ErrNoRows
		}
		qs, e := surveyQuestions(ctx, tx, d.Survey)
		if e != nil {
			return e
		}
		generalQs, per := surveySplitQuestions(qs)
		perQuestions = per
		generalSums := make([]int, len(generalQs))
		for _, q := range generalQs {
			stat := evaluationQuestion{ID: q.ID, Body: q.Body, Type: q.Type}
			for _, o := range q.Options {
				stat.Options = append(stat.Options, evaluationOption{Text: o.Text})
			}
			d.General = append(d.General, stat)
		}
		var filterQ, filterV string
		d.Filters, filterQ, filterV = surveyFilterOptions(qs, d.Filter)
		if d.Filter != "" && filterQ == "" {
			return errInvalidEvaluationFilter
		}
		d.FilterLabel = "همه پاسخ‌ها"
		for _, f := range d.Filters {
			if f.Selected {
				d.FilterLabel = f.Label
			}
		}
		filterJSON := []byte("{}")
		if filterQ != "" {
			filterJSON, _ = json.Marshal(map[string][]string{filterQ: {filterV}})
		}
		d.Items = make([]evaluationItem, len(d.Survey.Items))
		sums := make([][]int, len(d.Items))
		for i, it := range d.Survey.Items {
			d.Items[i] = evaluationItem{Index: i, Name: it.Name, Questions: make([]evaluationQuestion, len(per))}
			sums[i] = make([]int, len(per))
			for j, q := range per {
				a := evaluationQuestion{ID: q.ID, Body: q.Body, Type: q.Type}
				for _, o := range q.Options {
					a.Options = append(a.Options, evaluationOption{Text: o.Text})
				}
				d.Items[i].Questions[j] = a
			}
		}
		rows, e := tx.QueryContext(ctx, `SELECT respondent_name,respondent_mobile,answers,item_answers FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2 AND answers @> $3::jsonb ORDER BY id DESC`, u.TenantID, id, string(filterJSON))
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var name, mobile string
			var generalRaw, raw []byte
			if e = rows.Scan(&name, &mobile, &generalRaw, &raw); e != nil {
				return e
			}
			var general map[string][]string
			var items map[string]map[string][]string
			if e = json.Unmarshal(generalRaw, &general); e != nil {
				return e
			}
			if e = json.Unmarshal(raw, &items); e != nil {
				return e
			}
			if filterQ != "" {
				matched := false
				for _, v := range general[filterQ] {
					if v == filterV {
						matched = true
					}
				}
				if !matched {
					continue
				}
			}
			d.Responses++
			for j, q := range generalQs {
				stat := &d.General[j]
				values := general[strconv.FormatInt(q.ID, 10)]
				if len(values) > 0 {
					stat.Answered++
				}
				for _, v := range values {
					if q.Type == "scale" && v == "na" {
						stat.Unavailable++
						continue
					}
					n, e := strconv.Atoi(v)
					if e == nil && n >= 0 && n < len(stat.Options) {
						stat.Options[n].Count++
						if q.Type == "scale" {
							stat.Valid++
							generalSums[j] += n + 1
						}
					}
				}
			}
			for key, answers := range items {
				idx, e := strconv.Atoi(key)
				if e != nil || idx < 0 || idx >= len(d.Items) {
					return fmt.Errorf("invalid stored item index")
				}
				it := &d.Items[idx]
				it.Responses++
				for j, q := range per {
					stat := &it.Questions[j]
					vals := answers[strconv.FormatInt(q.ID, 10)]
					if len(vals) > 0 {
						stat.Answered++
					}
					for _, v := range vals {
						if q.Type == "scale" && v == "na" {
							stat.Unavailable++
							continue
						}
						n, e := strconv.Atoi(v)
						if e == nil && n >= 0 && n < len(stat.Options) {
							stat.Options[n].Count++
							if q.Type == "scale" {
								stat.Valid++
								sums[idx][j] += n + 1
							}
						}
					}
				}
				if idx == itemIndex {
					d.Total++
					if d.Total > (d.Page-1)*15 && d.Total <= d.Page*15 {
						b, e := json.Marshal(answers)
						if e != nil {
							return e
						}
						display, e := surveyDisplayAnswers(per, b)
						if e != nil {
							return e
						}
						globalDisplay, e := surveyDisplayAnswers(generalQs, generalRaw)
						if e != nil {
							return e
						}
						display = append(globalDisplay, display...)
						d.Rows = append(d.Rows, surveyResponse{Name: name, Mobile: mobile, Answers: display})
					}
				}
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		for j := range d.General {
			q := &d.General[j]
			for k := range q.Options {
				if q.Answered > 0 {
					q.Options[k].Percent = fmt.Sprintf("%.1f", 100*float64(q.Options[k].Count)/float64(q.Answered))
				}
			}
			if q.Valid > 0 {
				q.Average = fmt.Sprintf("%.2f", float64(generalSums[j])/float64(q.Valid))
			}
		}
		for i := range d.Items {
			for j := range d.Items[i].Questions {
				q := &d.Items[i].Questions[j]
				for k := range q.Options {
					if q.Answered > 0 {
						q.Options[k].Percent = fmt.Sprintf("%.1f", 100*float64(q.Options[k].Count)/float64(q.Answered))
					}
				}
				if q.Valid > 0 {
					q.Average = fmt.Sprintf("%.2f", float64(sums[i][j])/float64(q.Valid))
				}
			}
		}
		for _, item := range d.Items {
			if item.Responses > 0 {
				d.EvaluatedItems++
			}
			d.Evaluations += item.Responses
		}
		d.Selected = d.Items[itemIndex]
		if d.Page > 1 {
			d.Prev = d.Page - 1
		}
		if d.Page*15 < d.Total {
			d.Next = d.Page + 1
		}
		return nil
	})
	if err != nil {
		if err == errInvalidEvaluationFilter {
			a.fail(w, r, 400, "فیلتر معتبر نیست.")
		} else {
			a.surveyFail(w, r, err)
		}
		return
	}
	if r.URL.Query().Get("format") == "csv" {
		surveyEvaluationSummaryCSV(w, &d)
		return
	}
	d.Comparison, err = buildSurveyComparison(d.Items, perQuestions, r.URL.Query())
	if err != nil {
		a.fail(w, r, http.StatusBadRequest, "تنظیمات مقایسه معتبر نیست.")
		return
	}
	for i := range d.Items {
		d.Items[i].Link = surveyComparisonURL(r.URL.Path, d.Filter, i, 0, d.Comparison)
	}
	if d.Prev > 0 {
		d.PrevURL = surveyComparisonURL(r.URL.Path, d.Filter, itemIndex, d.Prev, d.Comparison)
	}
	if d.Next > 0 {
		d.NextURL = surveyComparisonURL(r.URL.Path, d.Filter, itemIndex, d.Next, d.Comparison)
	}
	lastPage := (d.Total + 14) / 15
	if lastPage < 1 {
		lastPage = 1
	}
	if d.Page > lastPage {
		query := r.URL.Query()
		query.Set("page", strconv.Itoa(lastPage))
		http.Redirect(w, r, r.URL.Path+"?"+query.Encode(), http.StatusSeeOther)
		return
	}
	a.render(w, r, "panel", "survey_evaluation_results", "نتایج "+d.Survey.Title+" — OmegaForm", "", d)
}

var errInvalidEvaluationFilter = fmt.Errorf("invalid evaluation filter")

func (a *App) surveyEvaluationCSV(w http.ResponseWriter, r *http.Request, u *auth.User, id int64) {
	var s survey
	var general, per []surveyQuestion
	err := a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		var e error
		s, e = surveyLoad(ctx, tx, id, u.TenantID, false)
		if e != nil {
			return e
		}
		qs, e := surveyQuestions(ctx, tx, s)
		if e != nil {
			return e
		}
		general, per = surveySplitQuestions(qs)
		return nil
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
	headers := []string{"شناسه پاسخ", "نام", "شماره تماس", s.ItemLabel}
	for _, q := range general {
		headers = append(headers, q.Body)
	}
	for _, q := range per {
		headers = append(headers, q.Body)
	}
	for i := range headers {
		headers[i] = surveyCSVSafe(headers[i])
	}
	_ = cw.Write(headers)
	err = a.DB.InScope(r.Context(), surveyScope(u), func(ctx context.Context, tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, `SELECT id,respondent_name,respondent_mobile,answers,item_answers FROM survey_responses WHERE tenant_id=$1 AND survey_id=$2 ORDER BY id`, u.TenantID, id)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var rid int64
			var name, mobile string
			var graw, raw []byte
			if e = rows.Scan(&rid, &name, &mobile, &graw, &raw); e != nil {
				return e
			}
			g, e := surveyDisplayAnswers(general, graw)
			if e != nil {
				return e
			}
			var items map[string]map[string][]string
			if e = json.Unmarshal(raw, &items); e != nil {
				return e
			}
			for i, it := range s.Items {
				answer, ok := items[strconv.Itoa(i)]
				if !ok {
					continue
				}
				b, e := json.Marshal(answer)
				if e != nil {
					return e
				}
				p, e := surveyDisplayAnswers(per, b)
				if e != nil {
					return e
				}
				record := []string{strconv.FormatInt(rid, 10), name, mobile, it.Name}
				record = append(record, g...)
				record = append(record, p...)
				for j := range record {
					record[j] = surveyCSVSafe(record[j])
				}
				if e = cw.Write(record); e != nil {
					return e
				}
			}
		}
		return rows.Err()
	})
	cw.Flush()
	if err != nil || cw.Error() != nil {
		a.Log.Error("Evaluation CSV export failed", "err", err)
	}
}

// Export the displayed aggregates, including the selected filter, without
// converting user-provided text into spreadsheet formulas.
func surveyEvaluationSummaryCSV(w http.ResponseWriter, d *evaluationReport) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="survey-summary.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xef\xbb\xbf"))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"فیلتر", surveyCSVSafe(d.FilterLabel), "", "", "", "", "", "", "", ""})
	_ = cw.Write([]string{"مورد", "سؤال", "گزینه", "تعداد گزینه", "درصد", "تعداد پاسخ سؤال", "تعداد ارزیابی", "تجربه ندارم", "میانگین", "تعداد معتبر"})
	write := func(name string, responses int, q evaluationQuestion) {
		options := q.Options
		if len(options) == 0 {
			options = []evaluationOption{{}}
		}
		for _, o := range options {
			record := []string{name, q.Body, o.Text, strconv.Itoa(o.Count), o.Percent, strconv.Itoa(q.Answered), strconv.Itoa(responses), strconv.Itoa(q.Unavailable), q.Average, strconv.Itoa(q.Valid)}
			for i := range record {
				record[i] = surveyCSVSafe(record[i])
			}
			_ = cw.Write(record)
		}
	}
	for _, q := range d.General {
		write("عمومی", d.Responses, q)
	}
	for _, item := range d.Items {
		for _, q := range item.Questions {
			write(item.Name, item.Responses, q)
		}
	}
	cw.Flush()
}
