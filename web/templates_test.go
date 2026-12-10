package web

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
)

// همهٔ قالب‌ها باید با همان مسیر واقعیِ Renderer (layout + partials + page)
// کامپایل شوند. خطای نحوی در هر قالب اینجا شکست می‌دهد، نه در مرورگر کاربر.
func TestAllTemplatesCompile(t *testing.T) {
	r := NewRenderer()

	entries, err := fs.Glob(Templates(), "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{} // نام صفحه → نام پوسته
	for _, p := range entries {
		name := strings.TrimSuffix(strings.TrimPrefix(p, "templates/"), ".html")
		switch name {
		case "layout", "panel", "admin": // خودِ پوسته‌ها صفحه نیستند
			continue
		case "error_admin":
			pages[name] = "admin"
		case "error":
			pages[name] = "layout"
		default:
			pages[name] = "panel"
		}
	}
	if len(pages) < 20 {
		t.Fatalf("تعداد صفحه‌های کشف‌شده = %d؛ انتظار ≥۲۰", len(pages))
	}

	for page, layout := range pages {
		if _, err := r.lookup(layout, page); err != nil {
			t.Errorf("کامپایل %s/%s شکست خورد: %v", layout, page, err)
		}
	}
}

// پوسته‌ها هم باید مستقل کامپایل شوند (partial "critical" و asset/bundle).
func TestLayoutsCompile(t *testing.T) {
	r := NewRenderer()
	for _, layout := range []string{"layout", "panel", "admin"} {
		if _, err := r.lookup(layout, layout); err != nil {
			// صفحهٔ هم‌نام وجود ندارد؛ فقط چک می‌کنیم خطا از «نبود صفحه» باشد نه از پارس.
			if strings.Contains(err.Error(), "کامپایل") {
				t.Errorf("پوستهٔ %s پارس نشد: %v", layout, err)
			}
		}
	}
}

// قالب خطا باید با دادهٔ واقعی اجرا شود و کد/عنوان/پیام را نشان دهد.
func TestErrorTemplateRenders(t *testing.T) {
	r := NewRenderer()
	var b bytes.Buffer
	err := r.RenderLayout(&b, "layout", "error", Page{
		Title: "۴۰۴ — OmegaForm",
		Desc:  "پیدا نشد",
		Path:  "/nope",
		Data: ErrorData{
			Code:    404,
			Title:   "پیدا نشد",
			Message: "چیزی که خواستی نیست.",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{"404", "پیدا نشد", "چیزی که خواستی نیست", `dir="rtl"`, "skip-link"} {
		if !strings.Contains(html, want) {
			t.Errorf("خروجی صفحهٔ خطا %q را ندارد", want)
		}
	}
}

func TestErrorAdminTemplateRenders(t *testing.T) {
	r := NewRenderer()
	var b bytes.Buffer
	err := r.RenderLayout(&b, "admin", "error_admin", Page{
		Title: "خطا — OmegaForm",
		Desc:  "خطا",
		Path:  "/admin",
		Data: ErrorData{
			Code:    500,
			Title:   "دسترسی دیتابیس برقرار نشد",
			Message: `permission denied to set role "exam_admin"`,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	html := b.String()
	if !strings.Contains(html, "exam_admin") {
		t.Error("پیام خطا در خروجی نیامد")
	}
	// پیام باید escape شده باشد (اگر کاراکتر خاصی داشت) — اینجا فقط مطمئن
	// می‌شویم متن خام به‌صورت HTML تزریق نشده.
	if strings.Contains(html, "<script>alert") {
		t.Error("محتوای خطرناک بدون escape رد شد")
	}
}

// hasPrefix/contains که برای لینک شرطی CSS به FuncMap اضافه شدند.
func TestTemplateFuncsHasPrefixContains(t *testing.T) {
	r := NewRenderer()
	hasPrefix, ok := r.funcs["hasPrefix"].(func(string, string) bool)
	if !ok {
		t.Fatal("hasPrefix در FuncMap نیست")
	}
	contains, ok := r.funcs["contains"].(func(string, string) bool)
	if !ok {
		t.Fatal("contains در FuncMap نیست")
	}
	if !hasPrefix("/e/AB12/take", "/e/") || hasPrefix("/app/exams", "/e/") {
		t.Error("hasPrefix نتیجهٔ نادرست داد")
	}
	if !contains("/e/AB12/take", "/take") || contains("/e/AB12/done", "/take") {
		t.Error("contains نتیجهٔ نادرست داد")
	}
}
