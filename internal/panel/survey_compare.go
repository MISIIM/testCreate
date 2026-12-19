package panel

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type surveyCompareOption struct {
	Value, Label string
	Selected     bool
}
type surveyCompareItem struct {
	Index    int
	Name     string
	Selected bool
}
type surveyComparison struct {
	Options       []surveyCompareOption
	Items         []surveyCompareItem
	Choice, Error string
	Chart         surveyChartData
	Ready         bool
}

// Comparison controls are GET parameters only, never persistence. They are
// validated against the current tenant-scoped questions and list of items.
func buildSurveyComparison(items []evaluationItem, qs []surveyQuestion, values url.Values) (surveyComparison, error) {
	c := surveyComparison{}
	selected := values.Get("compare")
	var chosen surveyQuestion
	metric := ""
	found := false
	for _, q := range qs {
		if !q.Choice() {
			continue
		}
		key := strconv.FormatInt(q.ID, 10)
		if q.Type == "scale" {
			v := key + ":average"
			c.Options = append(c.Options, surveyCompareOption{Value: v, Label: q.Body + " — میانگین"})
		}
		for i, o := range q.Options {
			v := key + ":" + strconv.Itoa(i)
			c.Options = append(c.Options, surveyCompareOption{Value: v, Label: q.Body + " — " + o.Text})
		}
		if q.Type == "scale" {
			v := key + ":na"
			c.Options = append(c.Options, surveyCompareOption{Value: v, Label: q.Body + " — تجربه ندارم"})
		}
	}
	if len(c.Options) == 0 {
		return c, nil
	}
	if selected == "" {
		selected = c.Options[0].Value
	}
	for i := range c.Options {
		if c.Options[i].Value == selected {
			c.Options[i].Selected = true
			found = true
		}
	}
	if !found {
		return c, fmt.Errorf("invalid comparison question")
	}
	parts := strings.Split(selected, ":")
	id, _ := strconv.ParseInt(parts[0], 10, 64)
	metric = parts[1]
	qindex := -1
	for i, q := range qs {
		if q.ID == id {
			chosen = q
			qindex = i
			break
		}
	}
	if qindex < 0 {
		return c, fmt.Errorf("invalid comparison question")
	}
	chosenItems := map[int]bool{}
	if values.Get("compare_apply") == "1" {
		if len(values["compare_item"]) > 10 {
			return c, fmt.Errorf("too many items to compare")
		}
		for _, v := range values["compare_item"] {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n >= len(items) || strconv.Itoa(n) != v || chosenItems[n] {
				return c, fmt.Errorf("invalid comparison item")
			}
			chosenItems[n] = true
		}
	} else {
		for i := 0; i < len(items) && i < 10; i++ {
			chosenItems[i] = true
		}
	}
	c.Choice = selected
	for i, it := range items {
		c.Items = append(c.Items, surveyCompareItem{Index: i, Name: it.Name, Selected: chosenItems[i]})
	}
	if len(chosenItems) == 0 {
		c.Error = "برای مقایسه حداقل یک مورد انتخاب کنید."
		return c, nil
	}
	name := ""
	if metric == "average" {
		name = "میانگین"
	} else if metric == "na" {
		name = "تجربه ندارم"
	} else {
		n, _ := strconv.Atoi(metric)
		name = chosen.Options[n].Text
	}
	c.Chart = surveyChartData{Title: chosen.Body + " — " + name, Kind: "compare", Description: "مبنای هر ردیف پاسخ‌های همان سؤال و همان مورد است؛ تعداد پاسخ‌ها و ترکیب پاسخ‌دهندگان ممکن است متفاوت باشند."}
	for i, it := range items {
		if !chosenItems[i] {
			continue
		}
		q := it.Questions[qindex]
		row := surveyChartRow{Label: it.Name, Denominator: q.Answered, Answered: q.Answered}
		switch metric {
		case "average":
			row.Count = q.Valid
			row.Unavailable = q.Unavailable
			row.Denominator = q.Valid
			row.Unit = fmt.Sprintf("از %d", len(q.Options))
			row.Available = q.Valid > 0
			row.Value = q.Average
			if row.Available {
				v, _ := strconv.ParseFloat(q.Average, 64)
				row.Width = chartWidth(v, float64(len(q.Options)))
			} else {
				row.Width = "0.0"
			}
		case "na":
			row.Count = q.Unavailable
			row.Available = q.Answered > 0
			row.Value = chartPercent(row.Count, row.Denominator)
			row.Width = row.Value
			row.Unit = "٪"
		default:
			n, _ := strconv.Atoi(metric)
			row.Count = q.Options[n].Count
			row.Available = q.Answered > 0
			row.Value = chartPercent(row.Count, row.Denominator)
			row.Width = row.Value
			row.Unit = "٪"
		}
		c.Chart.Rows = append(c.Chart.Rows, row)
	}
	if metric == "average" {
		c.Chart.Kind = "compare-average"
		c.Chart.Description = "میانگین بر پایه پاسخ‌های معتبر هر مورد است؛ «تجربه ندارم» محاسبه نمی‌شود. تعداد و ترکیب پاسخ‌دهندگان ممکن است متفاوت باشند."
	}
	c.Ready = true
	return c, nil
}

// Build a complete relative URL so template URL escaping cannot turn query
// separators into escaped data. Every component comes from validated state.
func surveyComparisonURL(path, filter string, item, page int, c surveyComparison) string {
	v := url.Values{"item": {strconv.Itoa(item)}, "filter": {filter}}
	if page > 0 {
		v.Set("page", strconv.Itoa(page))
	}
	if len(c.Options) > 0 {
		v.Set("compare_apply", "1")
		v.Set("compare", c.Choice)
		for _, it := range c.Items {
			if it.Selected {
				v.Add("compare_item", strconv.Itoa(it.Index))
			}
		}
	}
	return path + "?" + v.Encode()
}
