package admin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/panel"
)

const (
	maxLibraryImageBytes = 10 << 20
	maxLibraryImageSide  = 1800
	maxLibraryImagePixel = 36_000_000
	mediaPageSize        = 36
)

var mediaIDPattern = regexp.MustCompile(`^[a-f0-9-]{36}$`)

type MediaItem struct {
	ID, Name, MIME, Kind, Owner, URL, SizeLabel, Created, Origin string
	Width, Height                                                int
	Bytes                                                        int64
	Used, CanDelete, LogoSelected, FaviconSelected               bool
}

type mediaView struct {
	Items                       []MediaItem
	Page, Pages, Total          int
	PrevURL, NextURL, Notice    string
	CurrentLogo, CurrentFavicon string
}

// Media renders the global media library with paging across tenant and site uploads.
func (a *App) Media(w http.ResponseWriter, r *http.Request) {
	v := mediaView{Page: 1, Notice: r.URL.Query().Get("ok")}
	if p, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && p > 0 {
		v.Page = p
	}
	v.CurrentLogo, v.CurrentFavicon = "/site-assets/logo", "/site-assets/favicon"
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM site_media) + (SELECT count(*) FROM files)`).Scan(&v.Total); err != nil {
			return err
		}
		v.Pages = (v.Total + mediaPageSize - 1) / mediaPageSize
		if v.Pages < 1 {
			v.Pages = 1
		}
		if v.Page > v.Pages {
			v.Page = v.Pages
		}
		rows, err := tx.QueryContext(ctx, `
		SELECT id, name, mime, width_px, height_px, size_bytes, kind, owner_name,
		       created_at, used, logo_selected, favicon_selected, source
			  FROM (
				SELECT m.id::text AS id, m.name, m.mime, m.width_px, m.height_px, m.size_bytes,
				       'کتابخانه'::text AS kind, ''::text AS owner_name, m.created_at,
			       EXISTS (SELECT 1 FROM key_value_settings s
				                WHERE s.key IN ('site_logo_media_id','site_favicon_media_id')
				                  AND s.value=m.id::text) AS used,
			       EXISTS (SELECT 1 FROM key_value_settings s WHERE s.key='site_logo_media_id' AND s.value=m.id::text) AS logo_selected,
			       EXISTS (SELECT 1 FROM key_value_settings s WHERE s.key='site_favicon_media_id' AND s.value=m.id::text) AS favicon_selected,
			       'site'::text AS source
				  FROM site_media m
				UNION ALL
				SELECT f.id::text, COALESCE(q.exam_title, CASE WHEN f.kind='question_image' THEN 'تصویر سؤال' ELSE f.kind END),
				       f.mime, f.width_px, f.height_px, f.size_bytes, f.kind, COALESCE(t.name,''), f.created_at,
			       (EXISTS (SELECT 1 FROM questions q2 WHERE q2.image_file_id=f.id AND q2.deleted_at IS NULL)
			        OR EXISTS (SELECT 1 FROM key_value_settings s
			                    WHERE s.key IN ('site_logo_media_id','site_favicon_media_id') AND s.value=f.id::text)),
			       EXISTS (SELECT 1 FROM key_value_settings s WHERE s.key='site_logo_media_id' AND s.value=f.id::text),
			       EXISTS (SELECT 1 FROM key_value_settings s WHERE s.key='site_favicon_media_id' AND s.value=f.id::text),
			       'tenant'::text
				  FROM files f
				  LEFT JOIN tenants t ON t.id=f.tenant_id
				  LEFT JOIN LATERAL (
				      SELECT e.title AS exam_title FROM questions q JOIN exams e ON e.id=q.exam_id
				       WHERE q.image_file_id=f.id ORDER BY q.id DESC LIMIT 1
				  ) q ON true
			) media
			 ORDER BY created_at DESC, id
			 LIMIT $1 OFFSET $2`, mediaPageSize, (v.Page-1)*mediaPageSize)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item MediaItem
			var created time.Time
			var source string
			if err := rows.Scan(&item.ID, &item.Name, &item.MIME, &item.Width, &item.Height, &item.Bytes,
				&item.Kind, &item.Owner, &created, &item.Used, &item.LogoSelected, &item.FaviconSelected, &source); err != nil {
				return err
			}
			item.Created = created.Format("2006-01-02 15:04")
			item.SizeLabel = fmt.Sprintf("%.2f مگابایت", float64(item.Bytes)/(1024*1024))
			item.URL = "/admin/media/" + item.ID + "/file"
			item.CanDelete = !item.Used
			item.Origin = source
			v.Items = append(v.Items, item)
		}
		return rows.Err()
	})
	if err != nil {
		a.Log.Error("Failed to read media library", "err", err)
		a.fail(w, r, err)
		return
	}
	if v.Page > 1 {
		v.PrevURL = fmt.Sprintf("/admin/media?page=%d", v.Page-1)
	}
	if v.Page < v.Pages {
		v.NextURL = fmt.Sprintf("/admin/media?page=%d", v.Page+1)
	}
	a.render(w, r, "admin_media", "کتابخانه چندرسانه‌ای — پنل مدیر", "تصاویر سایت و سؤال‌ها؛ بارگذاری‌ها پیش از ذخیره بهینه می‌شوند.", v)
}

// loadBrandMedia returns image assets for the in-place branding picker.
func (a *App) loadBrandMedia(ctx context.Context) ([]MediaItem, error) {
	items := make([]MediaItem, 0)
	err := a.DB.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, name, mime, width_px, height_px, size_bytes, source
			  FROM (
				SELECT m.id::text AS id, m.name, m.mime, m.width_px, m.height_px, m.size_bytes,
				       'site'::text AS source, m.created_at
				  FROM site_media m
				UNION ALL
				SELECT f.id::text, COALESCE((SELECT e.title FROM questions q JOIN exams e ON e.id=q.exam_id
					WHERE q.image_file_id=f.id ORDER BY q.id DESC LIMIT 1), 'تصویر سؤال'),
				       f.mime, f.width_px, f.height_px, f.size_bytes, 'tenant'::text, f.created_at
				  FROM files f WHERE f.mime IN ('image/png','image/jpeg','image/webp')
			) media ORDER BY created_at DESC, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item MediaItem
			if err := rows.Scan(&item.ID, &item.Name, &item.MIME, &item.Width, &item.Height, &item.Bytes, &item.Origin); err != nil {
				return err
			}
			item.URL = "/admin/media/" + item.ID + "/file"
			item.SizeLabel = fmt.Sprintf("%.2f مگابایت", float64(item.Bytes)/(1024*1024))
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

// UploadMedia safely decodes, downsizes and stores a new image in the site library.
func (a *App) UploadMedia(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 22<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		http.Error(w, "حجم درخواست از سقف مجاز بیشتر است (حداکثر ۱۰ مگابایت برای تصویر).", http.StatusRequestEntityTooLarge)
		return
	}
	file, header, err := r.FormFile("media_file")
	if err != nil {
		http.Error(w, "یک تصویر انتخاب کنید.", http.StatusBadRequest)
		return
	}
	defer file.Close()
	if header.Size > maxLibraryImageBytes {
		http.Error(w, "حجم تصویر نباید بیشتر از ۱۰ مگابایت باشد.", http.StatusRequestEntityTooLarge)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxLibraryImageBytes+1))
	if err != nil || len(raw) > maxLibraryImageBytes {
		http.Error(w, "خواندن تصویر ناموفق بود یا حجم آن زیاد است.", http.StatusBadRequest)
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") {
		http.Error(w, "فقط تصویر PNG یا JPEG معتبر پذیرفته می‌شود.", http.StatusBadRequest)
		return
	}
	if cfg.Width < 16 || cfg.Height < 16 || int64(cfg.Width)*int64(cfg.Height) > maxLibraryImagePixel {
		http.Error(w, "ابعاد تصویر بیش از حد مجاز است.", http.StatusBadRequest)
		return
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		http.Error(w, "محتوای تصویر کامل یا معتبر نیست.", http.StatusBadRequest)
		return
	}
	optimized := panel.FitImage(decoded, maxLibraryImageSide)
	var out bytes.Buffer
	mime := "image/png"
	if format == "jpeg" {
		mime = "image/jpeg"
		if err := jpeg.Encode(&out, optimized, &jpeg.Options{Quality: 90}); err != nil {
			http.Error(w, "بهینه‌سازی تصویر ناموفق بود.", http.StatusBadRequest)
			return
		}
	} else if err := png.Encode(&out, optimized); err != nil {
		http.Error(w, "بهینه‌سازی تصویر ناموفق بود.", http.StatusBadRequest)
		return
	}
	if out.Len() == 0 || out.Len() > maxLibraryImageBytes {
		http.Error(w, "حجم نسخهٔ بهینه‌شده هنوز بیش از ۱۰ مگابایت است؛ تصویر را کوچک‌تر کنید.", http.StatusBadRequest)
		return
	}
	if a.UploadDir == "" {
		http.Error(w, "مسیر ذخیره‌سازی رسانه تنظیم نشده است.", http.StatusServiceUnavailable)
		return
	}
	id, err := newMediaID()
	if err != nil {
		http.Error(w, "شناسهٔ فایل ساخته نشد.", http.StatusInternalServerError)
		return
	}
	name := cleanMediaName(header.Filename)
	if name == "" {
		name = "تصویر"
	}
	bounds := optimized.Bounds()
	sum := sha256.Sum256(out.Bytes())
	dir := filepath.Join(a.UploadDir, "site-media")
	if err := os.MkdirAll(dir, 0750); err != nil {
		http.Error(w, "مسیر ذخیره‌سازی رسانه در دسترس نیست.", http.StatusInternalServerError)
		return
	}
	path := filepath.Join(dir, id+".img")
	if err := writeAtomic(path, out.Bytes()); err != nil {
		http.Error(w, "ذخیره تصویر ناموفق بود.", http.StatusInternalServerError)
		return
	}
	uid := int64(0)
	if u := auth.From(r.Context()); u != nil {
		uid = u.ID
	}
	err = a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var createdBy any
		if uid > 0 {
			createdBy = uid
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO site_media(id,name,mime,width_px,height_px,size_bytes,sha256,created_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, name, mime, bounds.Dx(), bounds.Dy(), out.Len(), sum[:], createdBy)
		return err
	})
	if err != nil {
		_ = os.Remove(path)
		a.Log.Error("Failed to save media", "err", err)
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/media?ok=upload", http.StatusSeeOther)
}

func cleanMediaName(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	return name
}

func newMediaID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".media-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func (a *App) mediaFileInfo(ctx context.Context, id string) (path, mime string, ok bool) {
	if !mediaIDPattern.MatchString(id) {
		return "", "", false
	}
	err := a.DB.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT mime FROM site_media WHERE id=$1`, id).Scan(&mime)
		if err == nil {
			path = filepath.Join(a.UploadDir, "site-media", id+".img")
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT mime FROM files WHERE id=$1`, id).Scan(&mime)
		if err == nil {
			path = filepath.Join(a.UploadDir, id+".img")
		}
		return err
	})
	if err != nil {
		return "", "", false
	}
	if mime != "image/png" && mime != "image/jpeg" && mime != "image/webp" {
		return "", "", false
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return "", "", false
	}
	return path, mime, true
}

func (a *App) serveMediaID(w http.ResponseWriter, r *http.Request, id string) bool {
	path, mime, ok := a.mediaFileInfo(r.Context(), id)
	if !ok {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return false
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	http.ServeContent(w, r, id, st.ModTime(), f)
	return true
}

func (a *App) MediaFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !a.serveMediaID(w, r, id) {
		http.NotFound(w, r)
	}
}

func (a *App) UseMediaAsBrand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	field := r.PathValue("target")
	if field != "logo" && field != "favicon" {
		http.NotFound(w, r)
		return
	}
	if _, _, ok := a.mediaFileInfo(r.Context(), id); !ok {
		http.NotFound(w, r)
		return
	}
	if a.SaveSetting == nil {
		http.Error(w, "ذخیره تنظیمات در دسترس نیست", http.StatusServiceUnavailable)
		return
	}
	if err := a.SaveSetting(r.Context(), "site_"+field+"_media_id", id); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.SaveSetting(r.Context(), "site_"+field+"_ext", ""); err != nil {
		a.fail(w, r, err)
		return
	}
	for _, ext := range []string{"png", "jpg"} {
		_ = os.Remove(filepath.Join(a.UploadDir, "site-branding", field+"."+ext))
	}
	if r.URL.Query().Get("from") == "settings" {
		http.Redirect(w, r, "/admin/settings?ok=branding", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/media?ok="+field, http.StatusSeeOther)
}

func (a *App) DeleteMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !mediaIDPattern.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	var path string
	deleted := false
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `DELETE FROM site_media m WHERE m.id=$1
			AND NOT EXISTS (SELECT 1 FROM key_value_settings s WHERE s.key IN ('site_logo_media_id','site_favicon_media_id') AND s.value=m.id::text)
			RETURNING m.id::text`, id).Scan(&id)
		if err == nil {
			path = filepath.Join(a.UploadDir, "site-media", id+".img")
			deleted = true
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		err = tx.QueryRowContext(ctx, `DELETE FROM files f WHERE f.id=$1
			AND NOT EXISTS (SELECT 1 FROM questions q WHERE q.image_file_id=f.id AND q.deleted_at IS NULL)
			AND NOT EXISTS (SELECT 1 FROM key_value_settings s WHERE s.key IN ('site_logo_media_id','site_favicon_media_id') AND s.value=f.id::text)
			RETURNING f.id::text`, id).Scan(&id)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		path = filepath.Join(a.UploadDir, id+".img")
		deleted = true
		return nil
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if deleted {
		_ = os.Remove(path)
		http.Redirect(w, r, "/admin/media?ok=delete", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/media?ok=used", http.StatusSeeOther)
}
