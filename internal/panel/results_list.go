package panel

import (
	"database/sql"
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

// Keep missing values distinct from an actual zero, both in the page and CSV.
func resultScoreValue(score sql.NullFloat64) string {
	if !score.Valid {
		return ""
	}
	return strconv.FormatFloat(score.Float64, 'f', 2, 64)
}

// A stored partial score is not a final mark while manual grading is pending.
func resultScoreDisplay(status string, score sql.NullFloat64) (string, bool) {
	switch status {
	case "in_progress":
		return "هنوز مشخص نیست", false
	case "submitted":
		return "در انتظار نتیجه", false
	case "pending_manual":
		if score.Valid {
			return resultScoreValue(score), true
		}
		return "در انتظار تصحیح", false
	case "graded", "auto_graded":
		if score.Valid {
			return resultScoreValue(score), false
		}
		return "نامشخص", false
	case "voided":
		return "باطل‌شده", false
	default:
		return "نامشخص", false
	}
}

func resultSubmittedDisplay(status string, submitted sql.NullTime) string {
	if submitted.Valid {
		return fmtLocal(submitted.Time)
	}
	if status == "in_progress" {
		return "هنوز ارسال نشده"
	}
	return "زمان ارسال ثبت نشده"
}
