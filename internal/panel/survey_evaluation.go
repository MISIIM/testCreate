package panel

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Item positions are immutable once a response exists, so old responses retain
// their meaning. Empty lists are ordinary surveys and use a non-null JSON array.
func parseSurveyItems(label, text string) ([]string, error) {
	names := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if utf8.RuneCountInString(name) > 200 {
			return nil, errors.New("نام هر مورد حداکثر ۲۰۰ نویسه است.")
		}
		for _, previous := range names {
			if previous == name {
				return nil, errors.New("نام موارد نباید تکراری باشد.")
			}
		}
		names = append(names, name)
	}
	if len(names) > 100 {
		return nil, errors.New("حداکثر ۱۰۰ مورد قابل تعریف است.")
	}
	if (len(names) > 0 && label == "") || (len(names) == 0 && label != "") || utf8.RuneCountInString(label) > 80 {
		return nil, errors.New("برای موارد، عنوانی تا ۸۰ نویسه و حداقل یک مورد وارد کنید؛ یا هر دو را خالی بگذارید.")
	}
	return names, nil
}

// surveySelected validates all item indices server-side, rejecting duplicates and
// values forged for another form. Indices are immutable after the first response.
func surveySelected(s survey, values []string) ([]surveyItem, error) {
	if len(values) == 0 || len(values) > s.SelectionLimit || len(values) > 30 {
		return nil, errors.New("حداقل یک مورد و حداکثر تعداد مجاز را انتخاب کنید.")
	}
	out := make([]surveyItem, 0, len(values))
	seen := map[int]bool{}
	for _, v := range values {
		i, err := strconv.Atoi(v)
		if err != nil || i < 0 || i >= len(s.Items) || strconv.Itoa(i) != v || seen[i] {
			return nil, errors.New("مورد انتخاب‌شده معتبر نیست.")
		}
		seen[i] = true
		out = append(out, s.Items[i])
	}
	return out, nil
}
func surveySplitQuestions(qs []surveyQuestion) (general, perItem []surveyQuestion) {
	for _, q := range qs {
		if q.PerItem {
			perItem = append(perItem, q)
		} else {
			general = append(general, q)
		}
	}
	return
}
func surveyItemQuestions(qs []surveyQuestion, itemIndex int) []surveyQuestion {
	out := make([]surveyQuestion, len(qs))
	copy(out, qs)
	for i := range out {
		out[i].FieldName = "item_" + strconv.Itoa(itemIndex) + "_q_" + strconv.FormatInt(out[i].ID, 10)
		out[i].Options = append([]surveyOption(nil), out[i].Options...)
	}
	return out
}

// First select the entities via a harmless GET; the final form contains only
// those selected. This is usable without scripting even with large lists.
func surveyPreparePage(d *surveyPage, values url.Values) {
	if len(d.Survey.Items) == 0 {
		return
	}
	if values.Get("step") != "items" {
		d.SelectStep = true
		d.Items = d.Survey.Items
		return
	}
	selected, err := surveySelected(d.Survey, values["item"])
	if err != nil {
		d.SelectStep = true
		d.Items = d.Survey.Items
		d.Error = err.Error()
		return
	}
	general, per := surveySplitQuestions(d.Questions)
	d.Questions = general
	d.Items = selected
	for i := range d.Items {
		d.Items[i].Questions = surveyItemQuestions(per, d.Items[i].Index)
	}
}
func surveyValidateAll(d *surveyPage, values url.Values) (map[string][]string, map[string]map[string][]string, bool) {
	if len(d.Survey.Items) == 0 {
		a, ok := validateSurveyAnswers(d.Questions, values)
		return a, map[string]map[string][]string{}, ok
	}
	selected, err := surveySelected(d.Survey, values["item"])
	if err != nil {
		d.Error = err.Error()
		d.SelectStep = true
		d.Items = d.Survey.Items
		return nil, nil, false
	}
	general, per := surveySplitQuestions(d.Questions)
	d.Questions = general
	d.Items = selected
	answers, valid := validateSurveyAnswers(d.Questions, values)
	itemAnswers := map[string]map[string][]string{}
	for i := range d.Items {
		item := &d.Items[i]
		item.Questions = surveyItemQuestions(per, item.Index)
		input := url.Values{}
		for _, q := range item.Questions {
			input["q_"+strconv.FormatInt(q.ID, 10)] = values[q.FieldName]
		}
		result, ok := validateSurveyAnswers(item.Questions, input)
		if !ok {
			valid = false
		}
		itemAnswers[strconv.Itoa(item.Index)] = result
	}
	return answers, itemAnswers, valid
}
