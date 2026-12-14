package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// دارایی‌های استاتیک در حافظه یکی می‌شوند تا هر صفحه به‌جای ۳ فایل CSS و
// چند فایل JS فقط دو درخواست بزند. فشرده‌سازی gzip جداگانه روی کل پاسخ‌ها
// انجام می‌شود (internal/httpx)، پس این‌جا فقط چسباندن است.
var (
	cssFiles = []string{
		"static/css/app.css",
		"static/css/forms.css",
		"static/css/panel.css",
		"static/css/auth.css",
		"static/css/checkbox.css", // shared controls come last in every layout
	}
	jsFiles = []string{
		"static/js/app.js",
		"static/js/panel.js",
	}

	bundleOnce sync.Once
	cssBundle  []byte
	jsBundle   []byte
)

func buildBundle(names []string) []byte {
	var buf bytes.Buffer
	for _, n := range names {
		b, err := assets.ReadFile(n)
		if err != nil {
			continue
		}
		buf.Write(b)
		if !bytes.HasSuffix(b, []byte("\n")) {
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes()
}

func bundles() {
	bundleOnce.Do(func() {
		cssBundle = buildBundle(cssFiles)
		jsBundle = buildBundle(jsFiles)
	})
}

// CSSBundle همه استایل‌های مشترک را برمی‌گرداند.
func CSSBundle() []byte { bundles(); return cssBundle }

// JSBundle همه رفتارهای مشترک پنل را برمی‌گرداند.
func JSBundle() []byte { bundles(); return jsBundle }

// ThemeJS اسکریپت کوچک تعیین تم است که داخل <head> درج می‌شود تا صفحه
// هرگز با پوسته اشتباه (فلش سفید) رندر نشود.
func ThemeJS() []byte {
	b, err := assets.ReadFile("static/js/theme.js")
	if err != nil {
		return nil
	}
	return b
}

// bundleVersion هش کوتاه باندل‌ها برای شکستن کش.
func bundleVersion() string {
	bundles()
	h := sha256.New()
	h.Write(cssBundle)
	h.Write(jsBundle)
	return hex.EncodeToString(h.Sum(nil))[:10]
}

// BundleURL نسخه‌دار آدرس باندل را می‌سازد: /static/b/site.css?v=...
func BundleURL(kind string) string {
	return "/static/b/site." + kind + "?v=" + assetVersion + "-" + bundleVersion()
}
