package panel

import (
	"bytes"
	"fmt"
	"html"
	"strings"
	"testing"

	"github.com/misiim/omegaform/web"
)

// The same title can belong to multiple exams. Each rendered link must retain
// its visible action while identifying the row by its title and exam code.
func TestExamTableActionAccessibleNames(t *testing.T) {
	exams := []ExamRow{
		{ID: 11, Title: "آزمون ریاضی", Code: "ABC123"},
		{ID: 12, Title: "آزمون ریاضی", Code: "XYZ456"},
		{ID: 13, Title: `English & فارسی "quoted" <test>`, Code: "DEF789"},
	}
	views := []struct {
		name, path string
		data       any
		results    bool
	}{
		{"exams", "/app/exams", examsData{Exams: exams, Page: 1, Pages: 1}, true},
		{"dashboard", "/app", dashData{Recent: exams}, false},
	}
	for _, view := range views {
		t.Run(view.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := web.NewRenderer().RenderLayout(&b, "panel", view.name, web.Page{Path: view.path, Data: view.data}); err != nil {
				t.Fatal(err)
			}
			out := b.String()
			for _, exam := range exams {
				title, code := html.EscapeString(exam.Title), html.EscapeString(exam.Code)
				manage := fmt.Sprintf(`<a class="p-btn sm" href="/app/exams/%d" aria-label="مدیریت آزمون %s، کد %s">مدیریت</a>`, exam.ID, title, code)
				if strings.Count(out, manage) != 1 {
					t.Errorf("missing or duplicated management link for exam %d: %s", exam.ID, manage)
				}
				if view.results {
					results := fmt.Sprintf(`<a class="p-btn sm" href="/app/exams/%d/results" aria-label="نتایج آزمون %s، کد %s">نتایج</a>`, exam.ID, title, code)
					if strings.Count(out, results) != 1 {
						t.Errorf("missing or duplicated results link for exam %d: %s", exam.ID, results)
					}
				}
			}
			if view.name == "dashboard" && !strings.Contains(out, `<th scope="col" role="columnheader"><span class="sr-only">عملیات</span></th>`) {
				t.Error("dashboard action column lacks an accessible header")
			}
			if strings.Contains(out, `<test>`) {
				t.Error("exam title was not safely escaped")
			}
		})
	}
}
