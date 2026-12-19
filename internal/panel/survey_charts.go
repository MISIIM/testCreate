package panel

import (
	"fmt"
	"math"
	"strconv"
)

// Charts contain only aggregate data already authorized by the results handler.
// Percentages use the number answering that question, including "not applicable".
type surveyChartRow struct {
	Label, Value, Unit                        string
	Count, Denominator, Unavailable, Answered int
	Width                                     string
	Available                                 bool
}
type surveyChartData struct {
	Title, Description, Kind, Average      string
	Answered, Valid, Unavailable, ScaleMax int
	Rows                                   []surveyChartRow
}

func chartPercent(count, denominator int) string {
	if denominator <= 0 {
		return "0.0"
	}
	return fmt.Sprintf("%.1f", 100*float64(count)/float64(denominator))
}
func surveyChoiceChart(title, kind string, answered, valid, unavailable int, average string, options []surveyChartRow) surveyChartData {
	d := surveyChartData{Title: title, Kind: kind, Answered: answered, Valid: valid, Unavailable: unavailable, Average: average, ScaleMax: len(options), Rows: options}
	for i := range d.Rows {
		d.Rows[i].Denominator = answered
		d.Rows[i].Available = answered > 0
		d.Rows[i].Width = chartPercent(d.Rows[i].Count, answered)
		d.Rows[i].Value = d.Rows[i].Width
		d.Rows[i].Unit = "٪"
	}
	if kind == "scale" {
		d.Rows = append(d.Rows, surveyChartRow{Label: "تجربه ندارم / قابل ارزیابی نیست", Count: unavailable, Denominator: answered, Width: chartPercent(unavailable, answered), Value: chartPercent(unavailable, answered), Unit: "٪", Available: answered > 0})
	}
	if kind == "multi_choice" {
		d.Description = "هر پاسخ می‌تواند شامل چند گزینه باشد؛ مجموع درصدها ممکن است بیش از ۱۰۰٪ شود."
	} else {
		d.Description = "درصد هر گزینه نسبت به پاسخ‌های همین سؤال است."
	}
	return d
}
func (q surveyQuestion) Chart() surveyChartData {
	rows := make([]surveyChartRow, 0, len(q.Options))
	for _, o := range q.Options {
		rows = append(rows, surveyChartRow{Label: o.Text, Count: o.Count})
	}
	return surveyChoiceChart(q.Body, q.Type, q.Answered, q.ValidCount, q.Unavailable, q.Average, rows)
}
func (q evaluationQuestion) Chart() surveyChartData {
	rows := make([]surveyChartRow, 0, len(q.Options))
	for _, o := range q.Options {
		rows = append(rows, surveyChartRow{Label: o.Text, Count: o.Count})
	}
	return surveyChoiceChart(q.Body, q.Type, q.Answered, q.Valid, q.Unavailable, q.Average, rows)
}
func chartWidth(value, max float64) string {
	if max <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return "0.0"
	}
	p := 100 * value / max
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	return strconv.FormatFloat(p, 'f', 1, 64)
}
