package web

import (
	"fmt"
	"html/template"
	"io"
	"strings"
	"sync"
	"time"
)

// Page داده‌ای است که هر صفحه دریافت می‌کند.
type Page struct {
	Title     string
	Desc      string
	Path      string
	Year      int
	Canonical string
	Data      any
	Flash     string
	User      any
}

// Renderer قالب‌ها را یک‌بار در راه‌اندازی کامپایل می‌کند (نه در هر درخواست).
type Renderer struct {
	mu    sync.RWMutex
	cache map[string]*template.Template
	funcs template.FuncMap
}

func NewRenderer() *Renderer {
	return &Renderer{
		cache: map[string]*template.Template{},
		funcs: template.FuncMap{
			"fa":  faDigits,
			"add": func(a, b int) int { return a + b },
			"now": time.Now,
		},
	}
}

// Render صفحه را در w می‌نویسد. اگر صفحه‌ای نبود، خطا می‌دهد.
func (r *Renderer) Render(w io.Writer, page string, data Page) error {
	t, err := r.lookup(page)
	if err != nil {
		return err
	}
	if data.Year == 0 {
		data.Year = time.Now().Year()
	}
	if data.Path == "" {
		data.Path = "/"
	}
	return t.ExecuteTemplate(w, "layout", data)
}

func (r *Renderer) lookup(page string) (*template.Template, error) {
	r.mu.RLock()
	t, ok := r.cache[page]
	r.mu.RUnlock()
	if ok {
		return t, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.cache[page]; ok {
		return t, nil
	}

	t, err := template.New("layout").Funcs(r.funcs).ParseFS(
		Templates(),
		"templates/layout.html",
		"templates/partials/*.html",
		"templates/"+page+".html",
	)
	if err != nil {
		return nil, fmt.Errorf("web: کامپایل قالب %q: %w", page, err)
	}
	r.cache[page] = t
	return t, nil
}

var digits = strings.NewReplacer(
	"0", "۰", "1", "۱", "2", "۲", "3", "۳", "4", "۴",
	"5", "۵", "6", "۶", "7", "۷", "8", "۸", "9", "۹",
)

// faDigits ارقام لاتین را برای نمایش فارسی می‌کند.
func faDigits(v any) string {
	return digits.Replace(fmt.Sprint(v))
}
