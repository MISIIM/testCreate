package panel

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestSurveyChartDenominatorsAndUnavailable(t *testing.T) {
	q := surveyQuestion{Body: "Scale", Type: "scale", Answered: 4, ValidCount: 2, Unavailable: 2, Average: "1.50", Options: []surveyOption{{Text: "Low", Count: 1}, {Text: "High", Count: 1}}}
	c := q.Chart()
	if len(c.Rows) != 3 || c.Rows[0].Value != "25.0" || c.Rows[2].Value != "50.0" || c.Valid != 2 || c.Average != "1.50" {
		t.Fatalf("bad distribution: %#v", c)
	}
	q.Answered = 0
	q.ValidCount = 0
	q.Unavailable = 0
	for i := range q.Options {
		q.Options[i].Count = 0
	}
	c = q.Chart()
	if c.Rows[0].Available || c.Rows[2].Available {
		t.Fatal("empty data must not be described as zero percent")
	}
	q.Type = "multi_choice"
	q.Answered = 2
	q.Options[0].Count = 2
	q.Options[1].Count = 2
	c = q.Chart()
	if c.Rows[0].Value != "100.0" || c.Rows[1].Value != "100.0" || !strings.Contains(c.Description, "بیش از") {
		t.Fatalf("multiple choice %#v", c)
	}
}
func TestSurveyComparisonSelectionAndMetrics(t *testing.T) {
	q := surveyQuestion{ID: 41, Body: "Quality", Type: "scale", Options: []surveyOption{{Text: "Bad"}, {Text: "Good"}}}
	items := []evaluationItem{{Index: 0, Name: "A", Questions: []evaluationQuestion{{Answered: 3, Valid: 2, Unavailable: 1, Average: "1.50", Options: []evaluationOption{{Count: 1}, {Count: 1}}}}}, {Index: 1, Name: "B", Questions: []evaluationQuestion{{Answered: 0, Options: []evaluationOption{{}, {}}}}}}
	c, e := buildSurveyComparison(items, []surveyQuestion{q}, url.Values{})
	if e != nil || !c.Ready || len(c.Chart.Rows) != 2 || c.Chart.Rows[0].Width != "75.0" || c.Chart.Rows[0].Denominator != 2 || c.Chart.Rows[1].Available {
		t.Fatalf("average: %#v %v", c, e)
	}
	c, e = buildSurveyComparison(items, []surveyQuestion{q}, url.Values{"compare_apply": {"1"}, "compare": {"41:na"}, "compare_item": {"0"}})
	if e != nil || c.Chart.Rows[0].Value != "33.3" || c.Chart.Rows[0].Count != 1 {
		t.Fatalf("na: %#v %v", c, e)
	}
	c, e = buildSurveyComparison(items, []surveyQuestion{q}, url.Values{"compare_apply": {"1"}, "compare": {"41:1"}, "compare_item": {"0"}})
	if e != nil || c.Chart.Rows[0].Value != "33.3" {
		t.Fatalf("option: %#v %v", c, e)
	}
	for _, bad := range []url.Values{{"compare": {"41:99"}}, {"compare_apply": {"1"}, "compare_item": {"0", "0"}}, {"compare_apply": {"1"}, "compare_item": {"2"}}} {
		if _, e = buildSurveyComparison(items, []surveyQuestion{q}, bad); e == nil {
			t.Errorf("accepted invalid %v", bad)
		}
	}
	c, e = buildSurveyComparison(items, []surveyQuestion{q}, url.Values{"compare_apply": {"1"}})
	if e != nil || c.Ready || c.Error == "" {
		t.Fatal("empty selection must prompt")
	}
	many := make([]evaluationItem, 20)
	for i := range many {
		many[i] = evaluationItem{Index: i, Name: strconv.Itoa(i), Questions: items[0].Questions}
	}
	c, e = buildSurveyComparison(many, []surveyQuestion{q}, url.Values{})
	if e != nil || len(c.Chart.Rows) != 10 {
		t.Fatalf("default count %d %v", len(c.Chart.Rows), e)
	}
	var selected []string
	for i := 0; i < 11; i++ {
		selected = append(selected, strconv.Itoa(i))
	}
	if _, e = buildSurveyComparison(many, []surveyQuestion{q}, url.Values{"compare_apply": {"1"}, "compare_item": selected}); e == nil {
		t.Fatal("accepted more than 10")
	}
}

func TestSurveyComparisonURLRoundTrip(t *testing.T) {
	c := surveyComparison{Choice: "41:na", Options: []surveyCompareOption{{}}, Items: []surveyCompareItem{{Index: 1, Selected: true}, {Index: 2, Selected: true}}}
	raw := surveyComparisonURL("/app/surveys/1/results", "21:0", 2, 3, c)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v := u.Query()
	if v.Get("filter") != "21:0" || v.Get("compare") != "41:na" || v.Get("page") != "3" || v.Get("item") != "2" || strings.Join(v["compare_item"], ",") != "1,2" {
		t.Fatalf("bad query %s", raw)
	}
}
