package admin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/misiim/omegaform/web"
)

func TestCleanMediaName(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"../../secret.png", "secret.png"},
		{`..\\private\\diagram.jpg`, "diagram.jpg"},
		{"   ", ""},
	} {
		if got := cleanMediaName(tc.input); got != tc.want {
			t.Errorf("cleanMediaName(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestNewMediaIDIsUUIDLike(t *testing.T) {
	id, err := newMediaID()
	if err != nil {
		t.Fatal(err)
	}
	if !mediaIDPattern.MatchString(id) {
		t.Fatalf("generated unsafe media ID %q", id)
	}
}

func TestMediaPageTemplateRenders(t *testing.T) {
	r := web.NewRenderer()
	var out strings.Builder
	page := mediaView{Page: 1, Pages: 1, Total: 1, CurrentLogo: "/site-assets/logo", CurrentFavicon: "/site-assets/favicon",
		Items: []MediaItem{{ID: "12345678-1234-4234-8234-123456789012", Name: "diagram.png", MIME: "image/png", Kind: "کتابخانه", URL: "/admin/media/12345678-1234-4234-8234-123456789012/file", SizeLabel: "۰٫۱ مگابایت", Width: 300, Height: 200, CanDelete: true}}}
	if err := r.RenderLayout(&out, "admin", "admin_media", web.Page{Title: "کتابخانه", Path: "/admin/media", CSRF: "token", Data: page}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "diagram.png") || strings.Contains(out.String(), "انتخاب لوگو") || strings.Contains(out.String(), "انتخاب آیکن") {
		t.Fatal("media library should show files without branding selection controls")
	}
}

func TestBrandMediaPickerRendersInSiteSettings(t *testing.T) {
	r := web.NewRenderer()
	var out strings.Builder
	data := settingsData{BrandMedia: []MediaItem{{ID: "12345678-1234-4234-8234-123456789012", Name: "brand.png", URL: "/admin/media/12345678-1234-4234-8234-123456789012/file"}}}
	if err := r.RenderLayout(&out, "admin", "admin_settings", web.Page{Title: "تنظیمات", Path: "/admin/settings", CSRF: "token", Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"انتخاب لوگو از کتابخانه", "انتخاب آیکن مرورگر از کتابخانه", "brand.png", "/admin/media/12345678-1234-4234-8234-123456789012/logo?from=settings"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("site settings picker is missing %q", want)
		}
	}
}

func TestMediaMuxPatternsDoNotConflict(t *testing.T) {
	mux := http.NewServeMux()
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	mux.Handle("GET /admin/media", h)
	mux.Handle("POST /admin/media/upload", h)
	mux.Handle("GET /admin/media/{id}/file", h)
	mux.Handle("POST /admin/media/{id}/{target}", h)
	mux.Handle("POST /admin/media/{id}/delete", h)
}
