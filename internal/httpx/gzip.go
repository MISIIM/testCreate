package httpx

import (
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
)

// Gzip پاسخ‌های متنی را فشرده می‌کند. بدون آن، ~۴۵ کیلوبایت CSS و HTML
// خام روی سیم می‌رفت و هر جابه‌جایی صفحه کند حس می‌شد.
//
// فونت (woff2)، تصویر و هر چیز از قبل فشرده رد می‌شود؛ پاسخ‌های کوچک‌تر از
// یک کیلوبایت هم دست نمی‌خورند چون سربار gzip از سودش بیشتر است.
func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		enc := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if strings.EqualFold(enc, "gzip") {
			return true
		}
	}
	return false
}

type gzipWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	status      int
	wroteHeader bool
	compress    bool
}

const minGzipSize = 1024

func (g *gzipWriter) WriteHeader(status int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	g.status = status

	if g.wantsCompression(status) {
		h := g.Header()
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		g.compress = true
		g.gz = gzip.NewWriter(g.ResponseWriter)
	}
	g.ResponseWriter.WriteHeader(status)
}

func (g *gzipWriter) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if g.compress {
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

// Flush برای پاسخ‌های جریانی (SSE) لازم است؛ اگر فشرده نداریم مستقیم رد می‌کنیم.
func (g *gzipWriter) Flush() {
	if g.compress && g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipWriter) Close() {
	if g.compress && g.gz != nil {
		_ = g.gz.Close()
	}
}

func (g *gzipWriter) wantsCompression(status int) bool {
	if status < 200 || status >= 300 || status == http.StatusNoContent {
		return false
	}
	ct := strings.ToLower(g.Header().Get("Content-Type"))
	switch {
	case ct == "":
		return false // بدون نوع مشخص، ریسک نمی‌کنیم
	case strings.HasPrefix(ct, "text/event-stream"):
		return false // جریان زنده: فشرده‌سازی بافر می‌کند
	case strings.HasPrefix(ct, "font/"), strings.HasPrefix(ct, "image/"),
		strings.HasPrefix(ct, "video/"), strings.HasPrefix(ct, "audio/"):
		return false
	case strings.HasPrefix(ct, "text/"),
		strings.Contains(ct, "json"),
		strings.Contains(ct, "javascript"),
		strings.Contains(ct, "svg"),
		strings.Contains(ct, "xml"):
	default:
		return false
	}
	if cl := g.Header().Get("Content-Length"); cl != "" {
		if n, err := strconv.Atoi(cl); err == nil && n < minGzipSize {
			return false
		}
	}
	return true
}
