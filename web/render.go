package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"strings"
	"sync"
	"time"
)

// Page داده‌ای است که هر صفحه دریافت می‌کند.
var siteBranding = struct {
	sync.RWMutex
	name, description, color string
}{name: "OmegaForm", color: "#2563eb"}

// SetSiteBranding به‌روزرسانی تنظیمات ظاهری سراسری را به‌صورت thread-safe انجام می‌دهد.
func SetSiteBranding(name, description, color string) {
	siteBranding.Lock()
	defer siteBranding.Unlock()
	if strings.TrimSpace(name) != "" {
		siteBranding.name = strings.TrimSpace(name)
	}
	siteBranding.description = strings.TrimSpace(description)
	validColor := len(color) == 7 && color[0] == '#'
	if validColor {
		for _, c := range color[1:] {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				validColor = false
				break
			}
		}
	}
	if validColor {
		siteBranding.color = color
	}
}

func siteName() string { siteBranding.RLock(); defer siteBranding.RUnlock(); return siteBranding.name }
func siteDescription() string {
	siteBranding.RLock()
	defer siteBranding.RUnlock()
	return siteBranding.description
}
func siteColor() string {
	siteBranding.RLock()
	defer siteBranding.RUnlock()
	return siteBranding.color
}

type Page struct {
	Title     string
	Desc      string
	Path      string
	Year      int
	Canonical string
	Data      any
	Flash     string
	User      any
	CSRF      string
	Theme     string // "dark" یا "light" — از کوکی خوانده می‌شود
	// Workspaces فهرست فضاهای کاری کاربر برای انتخابگر کنار منو.
	Workspaces any
}

// assetVersion در انتهای URL دارایی‌های استاتیک می‌آید تا کش یک‌ساله مرورگر
// باطل شود. بدون آن، کاربر نسخه قدیمی CSS را می‌بیند. مقدار پیش‌فرض از روی
// محتوای خود فایل‌ها ساخته می‌شود؛ پس هر تغییر CSS/JS خودکار نسخه را عوض می‌کند.
var (
	assetVersion = "dev"
)

func init() { assetVersion = staticHash() }

// SetVersion نسخه برنامه را کنار هش دارایی‌ها می‌گذارد (از main فراخوانی می‌شود).
func SetVersion(v string) {
	if v != "" {
		assetVersion = v + "-" + staticHash()
	}
}

// staticHash هش کوتاه CSS و JS جاسازی‌شده را می‌سازد.
func staticHash() string {
	h := sha256.New()
	_ = fs.WalkDir(assets, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(p, ".css") && !strings.HasSuffix(p, ".js") {
			return nil
		}
		if b, err := assets.ReadFile(p); err == nil {
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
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
			"siteName":        siteName,
			"siteDescription": siteDescription,
			"siteColor":       siteColor,
			"siteStyle": func() template.CSS {
				c := siteColor()
				return template.CSS("--brand-500:" + c + ";--brand-600:" + c + ";--brand-700:" + c)
			},
			"fa":  faDigits,
			"add": func(a, b int) int { return a + b },
			"initial": func(s string) string {
				for _, r := range s {
					return string(r)
				}
				return ""
			},
			"meter": func(cur, max int) int {
				if max <= 0 {
					return 0
				}
				p := cur * 100 / max
				if p > 100 {
					p = 100
				}
				return p
			},
			"meterClass": func(cur, max int) string {
				if max <= 0 {
					return ""
				}
				switch p := cur * 100 / max; {
				case p >= 100:
					return "full"
				case p >= 80:
					return "warn"
				}
				return ""
			},
			"now":       time.Now,
			"hasPrefix": strings.HasPrefix,
			"contains":  strings.Contains,
			// fieldErr پیام خطای فیلد را از panel.Errors می‌خواند؛ در قالب‌های
			// دیگر که Data از این نوع نیست، خالی برمی‌گردد.
			"fieldErr": func(data any, field string) string {
				if e, ok := data.(interface{ For(string) string }); ok {
					return e.For(field)
				}
				return ""
			},
			"fieldBad": func(data any, field string) bool {
				if e, ok := data.(interface{ Has(string) bool }); ok {
					return e.Has(field)
				}
				return false
			},
			"asset": func(path string) string {
				return path + "?v=" + assetVersion
			},
			// bundle آدرس نسخه‌دار باندل مشترک را می‌دهد (css یا js).
			"bundle": func(kind string) string {
				return BundleURL(kind)
			},
			// inline محتوای فایل را بدون اسکیپ داخل صفحه می‌گذارد (تم اولیه).
			"inline": func(path string) template.JS {
				switch path {
				case "/static/js/theme.js":
					return template.JS(ThemeJS())
				}
				return ""
			},
			// نسخه روی خود صفحه چاپ می‌شود تا از اسکرین‌شات معلوم باشد
			// کاربر کدام بیلد را می‌بیند (رفع سردرگمی کش قدیمی).
			"version": func() string { return VersionLabel() },
			"build":   func() Build { return BuildInfo() },
			// percent درصد مصرف را برای نوارها می‌سازد (۰ تا ۱۰۰).
			"percent": func(used, max int) int {
				if max <= 0 {
					return 0
				}
				p := used * 100 / max
				if p > 100 {
					return 100
				}
				return p
			},
			// planName کد پلن را به نام فارسی تبدیل می‌کند.
			"planName": func(code string) string {
				switch code {
				case "free":
					return "رایگان"
				case "trial":
					return "آزمایشی"
				case "basic":
					return "پایه"
				case "pro":
					return "حرفه‌ای"
				}
				return code
			},
		},
	}
}

// Render صفحه را با چیدمان عمومی در w می‌نویسد.
func (r *Renderer) Render(w io.Writer, page string, data Page) error {
	return r.RenderLayout(w, "layout", page, data)
}

// RenderLayout صفحه را با چیدمان دلخواه اجرا می‌کند.
// چیدمان‌ها: layout (عمومی)، panel (پنل مشتری)، admin (پنل مدیر)، exam (برگه آزمون).
func (r *Renderer) RenderLayout(w io.Writer, layout, page string, data Page) error {
	t, err := r.lookup(layout, page)
	if err != nil {
		return err
	}
	if data.Year == 0 {
		data.Year = time.Now().Year()
	}
	if data.Path == "" {
		data.Path = "/"
	}
	if data.Theme != "dark" {
		data.Theme = "light"
	}
	return t.ExecuteTemplate(w, layout, data)
}

func (r *Renderer) lookup(layout, page string) (*template.Template, error) {
	key := layout + "/" + page

	r.mu.RLock()
	t, ok := r.cache[key]
	r.mu.RUnlock()
	if ok {
		return t, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.cache[key]; ok {
		return t, nil
	}

	t, err := template.New(layout).Funcs(r.funcs).ParseFS(
		Templates(),
		"templates/"+layout+".html",
		"templates/partials/*.html",
		"templates/"+page+".html",
	)
	if err != nil {
		return nil, fmt.Errorf("web: کامپایل قالب %q/%q: %w", layout, page, err)
	}
	r.cache[key] = t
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
