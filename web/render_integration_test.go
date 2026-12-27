package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// رندر کامل صفحهٔ آزمون: ناوبری U3 باید در خروجی باشد و CSS درست لینک شود.
func TestExamTakePageRenders(t *testing.T) {
	r := NewRenderer()
	var b strings.Builder
	err := r.RenderLayout(&b, "layout", "exam_take", Page{
		Title: "آزمون نمونه",
		Desc:  "برگه آزمون",
		Path:  "/e/AB12CD34/take",
		Data: map[string]any{
			"Code": "AB12CD34", "Title": "آزمون نمونه",
			"Duration": 30, "Remaining": 1800,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	html := b.String()

	// CSS صفحه‌ای فقط برای همین مسیر
	if !strings.Contains(html, "exam.css") {
		t.Error("exam.css لینک نشد")
	}
	if strings.Contains(html, "exam_join.css") || strings.Contains(html, "exam_done.css") {
		t.Error("CSS صفحهٔ دیگر بارگذاری شد")
	}
	// نشانه‌های ناوبری U3 که exam.js به آن‌ها نیاز دارد
	for _, id := range []string{`id="qmap"`, `id="qmap-grid"`, `id="navbar"`,
		`id="prev"`, `id="next"`, `id="pos"`, `id="qcount"`} {
		if !strings.Contains(html, id) {
			t.Errorf("عنصر %s در صفحهٔ آزمون نیست", id)
		}
	}
	if !strings.Contains(html, "exam.js") {
		t.Error("exam.js بارگذاری نشد")
	}
	// CSS بحرانی باید inline بماند (ضد FOUC) و فقط یک نسخه باشد
	if n := strings.Count(html, "<style>html{background:"); n != 1 {
		t.Errorf("CSS بحرانی %d بار آمد، انتظار ۱", n)
	}
}

// مسیرهای مختلف آزمون باید CSS درست خودشان را بگیرند.
func TestExamCSSConditional(t *testing.T) {
	cases := []struct{ path, want, notWant string }{
		{"/e/AB12/take", "exam.css", "exam_join.css"},
		{"/e/AB12/join", "exam_join.css", "exam.css"},
		{"/e/AB12/done", "exam_done.css", "exam.css"},
	}
	r := NewRenderer()
	for _, c := range cases {
		var b strings.Builder
		if err := r.RenderLayout(&b, "layout", "exam_join", Page{
			Title: "x", Desc: "y", Path: c.path, Data: map[string]any{},
		}); err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		html := b.String()
		if !strings.Contains(html, c.want) {
			t.Errorf("%s: %s لینک نشد", c.path, c.want)
		}
		if strings.Contains(html, c.notWant) {
			t.Errorf("%s: %s نباید لینک شود", c.path, c.notWant)
		}
	}
}

// /app/exams/{id} باید exam_detail.css بگیرد؛ زیرمسیرها نه.
func TestExamDetailCSSConditional(t *testing.T) {
	r := NewRenderer()
	cases := []struct {
		path string
		want bool
	}{
		{"/app/exams/12", true},
		{"/app/exams", false},
		{"/app/exams/new", false},
		{"/app/exams/12/results", false},
		{"/app/exams/12/questions/new", false},
		{"/app/dashboard", false},
	}
	for _, c := range cases {
		var b strings.Builder
		if err := r.RenderLayout(&b, "panel", "exam_detail", Page{
			Title: "x", Desc: "y", Path: c.path,
			Data: map[string]any{"Exam": map[string]any{}},
		}); err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		got := strings.Contains(b.String(), "exam_detail.css")
		if got != c.want {
			t.Errorf("%s: exam_detail.css=%v، انتظار %v", c.path, got, c.want)
		}
	}
}

// صفحهٔ خطا باید کد وضعیت درست بدهد و تم داشته باشد.
func TestErrorPageStatusAndTheme(t *testing.T) {
	r := NewRenderer()
	for _, code := range []int{400, 403, 404, 409, 422, 429, 500, 503} {
		var b strings.Builder
		err := r.RenderLayout(&b, "layout", "error", Page{
			Title: ErrorTitle(code),
			Path:  "/x",
			Data:  ErrorData{Code: code, Title: ErrorTitle(code), Message: "پیام"},
		})
		if err != nil {
			t.Fatalf("%d: %v", code, err)
		}
		html := b.String()
		if !strings.Contains(html, ErrorTitle(code)) {
			t.Errorf("%d: عنوان در خروجی نیست", code)
		}
		if !strings.Contains(html, "err-code") {
			t.Errorf("%d: کلاس err-code در خروجی نیست", code)
		}
	}
}

// رندر مستقیم روی http.ResponseWriter هم کار می‌کند (هندلرها همین کار را
// می‌کنند). هدر no-store در لایهٔ هندلر ست می‌شود، نه در رندرر.
func TestRenderWritesToResponseWriter(t *testing.T) {
	w := httptest.NewRecorder()
	r := NewRenderer()
	if err := r.RenderLayout(w, "layout", "error", Page{
		Title: "x", Path: "/x", Data: ErrorData{Code: 404, Title: "پیدا نشد"},
	}); err != nil {
		t.Fatal(err)
	}
	if w.Body.Len() == 0 {
		t.Error("چیزی نوشته نشد")
	}
	if w.Code != http.StatusOK { // هدر وضعیت را هندلر ست می‌کند، نه رندرر
		t.Logf("کد پیش‌فرض رکوردر = %d (هندلر آن را عوض می‌کند)", w.Code)
	}
}

// Section navigation and question actions reflect the user's editing permissions.
func TestExamDetailSectionNavigationAndQuestionActions(t *testing.T) {
	for _, editable := range []bool{false, true} {
		data := map[string]any{
			"Exam":            map[string]any{"ID": "123", "Status": "published", "Questions": 1},
			"CanManageRoster": editable, "CanEditQuestion": editable,
			"ScheduleEditable": editable, "MonitorMode": "off", "RosterCount": 1,
			"Questions": []map[string]any{{"ID": "42", "Body": "متن", "ImageURL": "/image", "ImageDescription": map[string]any{"Valid": false}, "TypeLabel": "تستی", "Score": 1}},
		}
		var out strings.Builder
		if err := NewRenderer().RenderLayout(&out, "panel", "exam_detail", Page{Path: "/app/exams/123", Data: data}); err != nil {
			t.Fatalf("editable=%v: %v", editable, err)
		}
		html := out.String()
		for _, s := range []string{`href="#questions"`, `id="questions"`, `href="#exam-info-title"`, `id="exam-info-title"`, `href="/app/exams/123/results"`, `توضیح قابل دسترس برای این تصویر ثبت نشده است`} {
			if !strings.Contains(html, s) {
				t.Errorf("editable=%v: missing %s", editable, s)
			}
		}
		for _, s := range []string{`href="#participants"`, `id="participants"`, `/questions/42/edit`, `/questions/42/image-description`, `/app/exams/123/schedule`} {
			if strings.Contains(html, s) != editable {
				t.Errorf("editable=%v: unexpected presence of %s", editable, s)
			}
		}
		if strings.Contains(html, `class="xd-tab is-active"`) {
			t.Error("anchor navigation must not claim an untracked active section")
		}
	}
}

func TestRedesignedExamDoneStates(t *testing.T) {
	for _, c := range []struct {
		name, status, reason string
		showScore            bool
		want, missing        string
	}{
		{"visible score", "graded", "", true, "نمره شما:", "is-pending"},
		{"manual pending", "pending_manual", "", false, "پس از تصحیح توسط مدرس", "نمره شما:"},
		{"hidden score", "graded", "", false, "نتیجه توسط برگزارکننده اعلام می‌شود", "نمره شما:"},
		{"exit limit", "pending_manual", "exit_limit", false, "آزمون به علت خروج مکرر از صفحه پایان یافت", "نمره شما:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := map[string]any{"Attempt": map[string]any{"Status": c.status, "TerminationReason": c.reason, "Name": "نام", "Score": 17}, "Exam": map[string]any{"Title": "آزمون"}, "ShowScore": c.showScore, "Percent": 85}
			var out strings.Builder
			if err := NewRenderer().RenderLayout(&out, "layout", "exam_done", Page{Path: "/e/AB/done", Data: data}); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			if !strings.Contains(html, c.want) || strings.Contains(html, c.missing) {
				t.Errorf("unexpected result content")
			}
			for _, s := range []string{`id="main"`, `href="/"`, `پاسخ‌های شما ثبت شد`, `exam_done.css`} {
				if !strings.Contains(html, s) {
					t.Errorf("missing %s", s)
				}
			}
			if (strings.Contains(html, `role="alert"`)) != (c.reason == "exit_limit") {
				t.Error("termination alert mismatch")
			}
		})
	}
}

func TestRedesignedManualGradingForm(t *testing.T) {
	item := map[string]any{"QuestionID": 42, "Body": "پرسش", "MaxScoreStr": "3.00", "AnswerText": "پاسخ\nدوم", "ManualScore": "1.50", "Comment": "یادداشت"}
	data := map[string]any{"Exam": map[string]any{"ID": 7}, "AttemptID": 9, "Name": "شرکت‌کننده", "Total": "1.50", "Items": []map[string]any{item}, "Error": "خطای آزمون"}
	var out strings.Builder
	if err := NewRenderer().RenderLayout(&out, "panel", "attempt_grade", Page{Path: "/app/exams/7/attempts/9/grade", Data: data, CSRF: "test-token"}); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, s := range []string{`action="/app/exams/7/attempts/9/grade"`, `name="_csrf" value="test-token"`, `for="score_42"`, `name="score_42"`, `max="3.00"`, `value="1.50"`, `for="comment_42"`, `name="comment_42"`, `value="یادداشت"`, "پاسخ\nدوم", `role="alert"`, `class="grade-sticky-bar"`, `href="/app/exams/7/results"`} {
		if !strings.Contains(html, s) {
			t.Errorf("missing %s", s)
		}
	}
	if strings.Contains(html, `class="p-q-num grade-q-num" aria-hidden="true"`) {
		t.Error("question number must remain accessible")
	}
	data["Items"] = nil
	out.Reset()
	if err := NewRenderer().RenderLayout(&out, "panel", "attempt_grade", Page{Path: "/app/exams/7/attempts/9/grade", Data: data}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "سؤال تشریحی ندارد") || strings.Contains(out.String(), `name="score_42"`) {
		t.Error("invalid empty grading state")
	}
}
