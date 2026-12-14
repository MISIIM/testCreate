package panel

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type resultsFilter struct {
	Search, Sort, Status string
	Page                 int
}

func parseResultsFilter(v url.Values) resultsFilter {
	f := resultsFilter{Search: strings.TrimSpace(v.Get("q")), Sort: v.Get("sort"), Status: v.Get("status")}
	if len([]rune(f.Search)) > 100 {
		f.Search = string([]rune(f.Search)[:100])
	}
	if f.Sort != "newest" && f.Sort != "name" {
		f.Sort = "oldest"
	}
	switch f.Status {
	case "in_progress", "pending_manual", "graded", "submitted", "voided":
	default:
		f.Status = ""
	}
	f.Page, _ = strconv.Atoi(v.Get("page"))
	if f.Page < 1 {
		f.Page = 1
	}
	return f
}

func resultsListURL(examID int64, f resultsFilter) string {
	v := url.Values{}
	if f.Search != "" {
		v.Set("q", f.Search)
	}
	if f.Sort != "oldest" {
		v.Set("sort", f.Sort)
	}
	if f.Status != "" {
		v.Set("status", f.Status)
	}
	if f.Page > 1 {
		v.Set("page", strconv.Itoa(f.Page))
	}
	path := fmt.Sprintf("/app/exams/%d/results", examID)
	if len(v) != 0 {
		return path + "?" + v.Encode()
	}
	return path
}
