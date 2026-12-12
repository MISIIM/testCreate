package admin

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/misiim/omegaform/web"
)

var validSiteColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func hasWhiteTextContrast(color string) bool {
	var channels [3]float64
	for i := range channels {
		v := float64(hexByte(color[1+i*2:3+i*2])) / 255
		if v <= .04045 {
			channels[i] = v / 12.92
		} else {
			channels[i] = ((v + .055) / 1.055) * ((v + .055) / 1.055) * ((v + .055) / 1.055)
		}
	}
	luminance := .2126*channels[0] + .7152*channels[1] + .0722*channels[2]
	return (1.05 / (luminance + .05)) >= 4.5
}

func hexByte(s string) uint8 {
	var v uint8
	for _, c := range s {
		v *= 16
		switch {
		case c >= '0' && c <= '9':
			v += uint8(c - '0')
		case c >= 'a' && c <= 'f':
			v += uint8(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v += uint8(c-'A') + 10
		}
	}
	return v
}

// SaveBranding تنظیمات عمومی و فایل‌های برند را با اعتبارسنجی محدود ذخیره می‌کند.
func (a *App) SaveBranding(w http.ResponseWriter, r *http.Request) {
	if a.SaveSetting == nil {
		http.Error(w, "ذخیره تنظیمات در دسترس نیست", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 42<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		http.Error(w, "حجم اطلاعات ارسالی بیش از حد مجاز است", http.StatusRequestEntityTooLarge)
		return
	}
	name := strings.TrimSpace(r.FormValue("site_name"))
	desc := strings.TrimSpace(r.FormValue("site_description"))
	color := strings.TrimSpace(r.FormValue("site_color"))
	if name == "" || len([]rune(name)) > 60 {
		http.Error(w, "نام سایت باید بین ۱ تا ۶۰ نویسه باشد", http.StatusBadRequest)
		return
	}
	if len([]rune(desc)) > 240 {
		http.Error(w, "توضیحات حداکثر ۲۴۰ نویسه باشد", http.StatusBadRequest)
		return
	}
	if !validSiteColor.MatchString(color) {
		http.Error(w, "رنگ باید با قالب #RRGGBB وارد شود", http.StatusBadRequest)
		return
	}
	if !hasWhiteTextContrast(color) {
		http.Error(w, "برای خوانایی متن سفید، رنگ اصلی را تیره‌تر انتخاب کنید", http.StatusBadRequest)
		return
	}
	if err := a.storeBrandFile(w, r, "logo"); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := a.storeBrandFile(w, r, "favicon"); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	for key, val := range map[string]string{
		"site_name": name, "site_description": desc, "site_color": color,
		"support_contact": strings.TrimSpace(r.FormValue("support_contact")),
	} {
		if key == "support_contact" && len([]rune(val)) > 120 {
			val = string([]rune(val)[:120])
		}
		if err := a.SaveSetting(r.Context(), key, val); err != nil {
			a.Log.Error("ذخیره تنظیمات عمومی ناموفق", "key", key, "err", err)
			a.fail(w, r, err)
			return
		}
	}
	web.SetSiteBranding(name, desc, color)
	http.Redirect(w, r, "/admin/system?ok=branding", http.StatusSeeOther)
}

func (a *App) storeBrandFile(w http.ResponseWriter, r *http.Request, field string) error {
	f, header, err := r.FormFile(field)
	if err == http.ErrMissingFile {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if header.Size > 10<<20 {
		return fmt.Errorf("فایل %s نباید بیشتر از ۱۰ مگابایت باشد", field)
	}
	data, err := io.ReadAll(io.LimitReader(f, (10<<20)+1))
	if err != nil || len(data) > 10<<20 {
		return fmt.Errorf("خواندن فایل %s ناموفق بود یا حجم آن از ۱۰ مگابایت بیشتر است", field)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		return fmt.Errorf("فایل %s باید تصویر PNG یا JPEG معتبر باشد", field)
	}
	if cfg.Width < 16 || cfg.Height < 16 || cfg.Width > 3000 || cfg.Height > 3000 {
		return fmt.Errorf("ابعاد تصویر %s باید بین ۱۶ و ۳۰۰۰ پیکسل باشد", field)
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("محتوای تصویر %s کامل یا معتبر نیست", field)
	}
	var clean bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&clean, decoded, &jpeg.Options{Quality: 92})
	} else {
		err = png.Encode(&clean, decoded)
	}
	if err != nil || clean.Len() > 10<<20 {
		return fmt.Errorf("بهینه‌سازی تصویر %s انجام نشد یا حجم نسخهٔ امن آن از ۱۰ مگابایت بیشتر است", field)
	}
	data = clean.Bytes()
	if a.UploadDir == "" {
		return fmt.Errorf("مسیر ذخیره‌سازی فایل تنظیم نشده است")
	}
	dir := filepath.Join(a.UploadDir, "site-branding")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	ext := ".png"
	if format == "jpeg" {
		ext = ".jpg"
	}
	dst := filepath.Join(dir, field+ext)
	tmp, err := os.CreateTemp(dir, ".brand-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmpName, dst); err != nil {
		return err
	}
	for _, other := range []string{".png", ".jpg"} {
		if other != ext {
			_ = os.Remove(filepath.Join(dir, field+other))
		}
	}
	if a.SaveSetting != nil {
		if err := a.SaveSetting(r.Context(), "site_"+field+"_ext", strings.TrimPrefix(ext, ".")); err != nil {
			return err
		}
		if err := a.SaveSetting(r.Context(), "site_"+field+"_media_id", ""); err != nil {
			return err
		}
	}
	return nil
}

// BrandAsset تصویر برند را از پوشه پایدار رسانه می‌خواند و در نبود فایل، SVG درون برنامه را می‌دهد.
func (a *App) BrandAsset(w http.ResponseWriter, r *http.Request) {
	field := strings.TrimPrefix(r.URL.Path, "/site-assets/")
	if field != "logo" && field != "favicon" {
		http.NotFound(w, r)
		return
	}
	if mediaID, err := a.DB.Setting(r.Context(), "site_"+field+"_media_id"); err == nil && mediaID != "" {
		if a.serveMediaID(w, r, mediaID) {
			return
		}
	}
	ext, _ := a.DB.Setting(r.Context(), "site_"+field+"_ext")
	if (ext == "png" || ext == "jpg") && a.UploadDir != "" {
		path := filepath.Join(a.UploadDir, "site-branding", field+"."+ext)
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			http.ServeFile(w, r, path)
			return
		}
	}
	data, err := web.Static().Open("img/omegaform-mark.svg")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer data.Close()
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	_, _ = io.Copy(w, data)
}
