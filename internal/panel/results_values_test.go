package panel

import (
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func TestResultScoreDisplay(t *testing.T) {
	missing := sql.NullFloat64{}
	zero := sql.NullFloat64{Float64: 0, Valid: true}
	partial := sql.NullFloat64{Float64: 3.5, Valid: true}
	tests := []struct {
		status      string
		score       sql.NullFloat64
		want        string
		provisional bool
	}{
		{"in_progress", missing, "هنوز مشخص نیست", false},
		{"in_progress", partial, "هنوز مشخص نیست", false},
		{"submitted", partial, "در انتظار نتیجه", false},
		{"pending_manual", missing, "در انتظار تصحیح", false},
		{"pending_manual", zero, "0.00", true},
		{"pending_manual", partial, "3.50", true},
		{"graded", missing, "نامشخص", false},
		{"graded", zero, "0.00", false},
		{"auto_graded", partial, "3.50", false},
		{"voided", partial, "باطل‌شده", false},
		{"unexpected", partial, "نامشخص", false},
	}
	for i, tt := range tests {
		t.Run(fmt.Sprintf("%s/%d", tt.status, i), func(t *testing.T) {
			value, p := resultScoreDisplay(tt.status, tt.score)
			if value != tt.want || p != tt.provisional {
				t.Fatalf("got %q provisional %v", value, p)
			}
		})
	}
	if resultScoreValue(missing) != "" || resultScoreValue(zero) != "0.00" {
		t.Fatal("CSV must distinguish zero from NULL")
	}
}

func TestResultSubmittedDisplay(t *testing.T) {
	none := sql.NullTime{}
	if got := resultSubmittedDisplay("in_progress", none); got != "هنوز ارسال نشده" {
		t.Fatal(got)
	}
	if got := resultSubmittedDisplay("graded", none); got != "زمان ارسال ثبت نشده" {
		t.Fatal(got)
	}
	submitted := sql.NullTime{Valid: true, Time: time.Date(2025, 3, 1, 9, 10, 0, 0, time.UTC)}
	if got := resultSubmittedDisplay("in_progress", submitted); got != fmtLocal(submitted.Time) {
		t.Fatalf("recorded time was not respected: %q", got)
	}
}
