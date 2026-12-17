package panel

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestSurveyItemsValidation(t *testing.T) {
	for _, tc := range []struct {
		label, text string
		valid       bool
	}{
		{"", "", true}, {"Product", "A\nB", true}, {"", "A", false}, {"Product", "", false}, {"Product", "A\nA", false}, {strings.Repeat("x", 81), "A", false},
	} {
		_, err := parseSurveyItems(tc.label, tc.text)
		if (err == nil) != tc.valid {
			t.Errorf("items %q %q: %v", tc.label, tc.text, err)
		}
	}
	var lines []string
	for i := 0; i < 101; i++ {
		lines = append(lines, fmt.Sprint(i))
	}
	if _, err := parseSurveyItems("Item", strings.Join(lines, "\n")); err == nil {
		t.Fatal("accepted 101 items")
	}
}
func TestSurveyEvaluationSelectionAndAnswers(t *testing.T) {
	s := survey{SelectionLimit: 30}
	for i := 0; i < 100; i++ {
		s.Items = append(s.Items, surveyItem{Index: i, Name: fmt.Sprint(i)})
	}
	var selected []string
	for i := 0; i < 30; i++ {
		selected = append(selected, strconv.Itoa(i))
	}
	if _, e := surveySelected(s, selected); e != nil {
		t.Fatal(e)
	}
	for _, bad := range [][]string{nil, {"-1"}, {"100"}, {"01"}, {"0", "0"}, append(append([]string{}, selected...), "30")} {
		if _, e := surveySelected(s, bad); e == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	qs := []surveyQuestion{{ID: 1, Type: "scale", PerItem: true, Required: true, Options: []surveyOption{{Text: "Poor", Value: "0"}, {Text: "Good", Value: "1"}}}, {ID: 2, Type: "short_text", Required: true, FieldName: "q_2"}}
	form := url.Values{"item": {"0", "1"}, "q_2": {"Buyer"}, "item_0_q_1": {"1"}, "item_1_q_1": {"na"}}
	d := surveyPage{Survey: s, Questions: qs}
	general, items, ok := surveyValidateAll(&d, form)
	if !ok || general["2"][0] != "Buyer" || items["0"]["1"][0] != "1" || items["1"]["1"][0] != "na" {
		t.Fatalf("bad validated data: %#v %#v", general, items)
	}
	form.Set("item_1_q_1", "2")
	d = surveyPage{Survey: s, Questions: qs}
	if _, _, ok = surveyValidateAll(&d, form); ok {
		t.Fatal("invalid scale accepted")
	}
	form.Set("item_1_q_1", "na")
	form["item_0_q_1"] = []string{"0", "na"}
	d = surveyPage{Survey: s, Questions: qs}
	if _, _, ok = surveyValidateAll(&d, form); ok {
		t.Fatal("multiple scale options accepted")
	}
}
