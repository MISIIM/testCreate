package panel

import (
	"net/url"
	"strings"
	"testing"
)

func TestResultsFilterAndURL(t *testing.T) {
	f := parseResultsFilter(url.Values{"q": {"  test  "}, "sort": {"invalid"}, "status": {"bad"}, "page": {"-8"}})
	if f.Search != "test" || f.Sort != "oldest" || f.Status != "" || f.Page != 1 {
		t.Fatalf("unexpected filter: %+v", f)
	}
	f = parseResultsFilter(url.Values{"q": {strings.Repeat("آ", 120)}, "sort": {"newest"}, "status": {"graded"}, "page": {"3"}})
	if len([]rune(f.Search)) != 100 || f.Sort != "newest" || f.Status != "graded" || f.Page != 3 {
		t.Fatalf("unexpected filter: %+v", f)
	}
	u, err := url.Parse(resultsListURL(42, f))
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/app/exams/42/results" || u.Query().Get("page") != "3" || u.Query().Get("status") != "graded" || u.Query().Get("sort") != "newest" {
		t.Fatalf("unexpected URL %s", u)
	}
}
