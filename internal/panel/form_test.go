package panel

import "testing"

func TestErrorsAddDedupesPerField(t *testing.T) {
	var e Errors
	e.Add("title", "اول")
	e.Add("title", "دوم")
	e.Add("body", "سوم")

	if len(e) != 2 {
		t.Fatalf("تعداد خطاها = %d، انتظار ۲", len(e))
	}
	if got := e.For("title"); got != "اول" {
		t.Errorf("For(title) = %q، انتظار «اول»", got)
	}
	if got := e.For("body"); got != "سوم" {
		t.Errorf("For(body) = %q", got)
	}
	if got := e.First(); got != "اول" {
		t.Errorf("First() = %q", got)
	}
}

func TestErrorsLookups(t *testing.T) {
	var e Errors
	if !e.Empty() {
		t.Error("Errors خالی باید Empty() == true بدهد")
	}
	if e.First() != "" {
		t.Error("First() روی مجموعه خالی باید رشته خالی بدهد")
	}
	if e.Has("x") {
		t.Error("Has روی مجموعه خالی نباید true بدهد")
	}
	if e.For("x") != "" {
		t.Error("For روی فیلد غایب باید رشته خالی بدهد")
	}

	e.Add("form", "خطای کلی")
	if e.Empty() {
		t.Error("بعد از Add نباید Empty باشد")
	}
	if !e.Has("form") {
		t.Error("Has(form) باید true باشد")
	}
	if e.Has("title") {
		t.Error("Has(title) نباید true باشد")
	}
}

// Add نباید روی گیرندهٔ nil panic کند (قالب‌ها همیشه Errors صفر می‌گیرند).
func TestErrorsAddOnZeroValue(t *testing.T) {
	var e Errors
	e.Add("a", "b")
	if len(e) != 1 {
		t.Fatalf("len = %d", len(e))
	}
}
