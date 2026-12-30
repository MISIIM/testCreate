package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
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
			a.Log.Error("Failed to save general settings", "key", key, "err", err)
			a.fail(w, r, err)
			return
		}
	}
	web.SetSiteBranding(name, desc, color)
	http.Redirect(w, r, "/admin/settings?ok=branding", http.StatusSeeOther)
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
	id, err := newMediaID()
	if err != nil {
		return fmt.Errorf("شناسهٔ رسانه ساخته نشد")
	}
	name := cleanMediaName(header.Filename)
	if name == "" {
		name = field + ".png"
		if format == "jpeg" {
			name = field + ".jpg"
		}
	}
	mediaDir := filepath.Join(a.UploadDir, "site-media")
	if err := os.MkdirAll(mediaDir, 0750); err != nil {
		return err
	}
	mediaPath := filepath.Join(mediaDir, id+".img")
	if err := writeAtomic(mediaPath, data); err != nil {
		return err
	}
	bounds := decoded.Bounds()
	mime := "image/png"
	if format == "jpeg" {
		mime = "image/jpeg"
	}
	sum := sha256.Sum256(data)
	if a.DB == nil {
		_ = os.Remove(mediaPath)
		return fmt.Errorf("پایگاه دادهٔ رسانه در دسترس نیست")
	}
	if err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO site_media(id,name,mime,width_px,height_px,size_bytes,sha256)
			VALUES($1,$2,$3,$4,$5,$6,$7)`, id, name, mime, bounds.Dx(), bounds.Dy(), len(data), sum[:])
		return err
	}); err != nil {
		_ = os.Remove(mediaPath)
		return fmt.Errorf("ثبت تصویر در کتابخانه ناموفق بود")
	}
	if err := a.SaveSetting(r.Context(), "site_"+field+"_media_id", id); err != nil {
		_ = os.Remove(mediaPath)
		_ = a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, deleteErr := tx.ExecContext(ctx, `DELETE FROM site_media WHERE id=$1`, id)
			return deleteErr
		})
		return err
	}
	_ = a.SaveSetting(r.Context(), "site_"+field+"_ext", "")
	for _, ext := range []string{"png", "jpg"} {
		_ = os.Remove(filepath.Join(a.UploadDir, "site-branding", field+"."+ext))
	}
	return nil
}

// importLegacyBrandFile brings an image uploaded before the media-library integration
// into site_media so it appears in the library and can be selected like any other asset.
func (a *App) importLegacyBrandFile(ctx context.Context, field string) error {
	if field != "logo" && field != "favicon" {
		return nil
	}
	if a.DB == nil || a.SaveSetting == nil {
		return fmt.Errorf("ذخیره تنظیمات رسانه در دسترس نیست")
	}
	if id, err := a.DB.Setting(ctx, "site_"+field+"_media_id"); err == nil && id != "" {
		return nil
	}
	ext, err := a.DB.Setting(ctx, "site_"+field+"_ext")
	if err != nil || (ext != "png" && ext != "jpg") || a.UploadDir == "" {
		return nil
	}
	legacyPath := filepath.Join(a.UploadDir, "site-branding", field+"."+ext)
	data, err := os.ReadFile(legacyPath)
	if err != nil || len(data) == 0 || len(data) > 10<<20 {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width < 16 || cfg.Height < 16 || cfg.Width > 3000 || cfg.Height > 3000 {
		return nil
	}
	id, err := newMediaID()
	if err != nil {
		return err
	}
	mediaDir := filepath.Join(a.UploadDir, "site-media")
	if err := os.MkdirAll(mediaDir, 0750); err != nil {
		return err
	}
	mediaPath := filepath.Join(mediaDir, id+".img")
	if err := writeAtomic(mediaPath, data); err != nil {
		return err
	}
	mime := "image/png"
	if format == "jpeg" {
		mime = "image/jpeg"
	}
	sum := sha256.Sum256(data)
	if err := a.DB.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO site_media(id,name,mime,width_px,height_px,size_bytes,sha256)
			VALUES($1,$2,$3,$4,$5,$6,$7)`, id, field+"."+ext, mime, cfg.Width, cfg.Height, len(data), sum[:])
		return err
	}); err != nil {
		_ = os.Remove(mediaPath)
		return err
	}
	if err := a.SaveSetting(ctx, "site_"+field+"_media_id", id); err != nil {
		_ = os.Remove(mediaPath)
		_ = a.DB.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, deleteErr := tx.ExecContext(ctx, `DELETE FROM site_media WHERE id=$1`, id)
			return deleteErr
		})
		return err
	}
	_ = a.SaveSetting(ctx, "site_"+field+"_ext", "")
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
