package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/xlsxread"
)

// ImportRoster atomically replaces an exam's participant list from the first XLSX worksheet.
// Required columns (header row): name, mobile, identifier; optional: password.
func (a *App) ImportRoster(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil || !a.requireRole(w, r, "مدیریت فهرست شرکت‌کنندگان", u.CanOperate()) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "آزمون پیدا نشد", http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		http.Error(w, "فایل نامعتبر یا بزرگ‌تر از حد مجاز است", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "فایل XLSX را انتخاب کنید", http.StatusBadRequest)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (12<<20)+1))
	if err != nil || len(data) > 12<<20 {
		http.Error(w, "حداکثر حجم فایل ۱۲ مگابایت است", http.StatusBadRequest)
		return
	}
	rows, err := xlsxread.Read(data, 501)
	if err != nil || len(rows) < 2 {
		http.Error(w, "فایل XLSX معتبر نیست یا ردیفی ندارد", http.StatusBadRequest)
		return
	}
	headers := map[string]int{}
	for i, h := range rows[0] {
		headers[normalizeHeader(h)] = i
	}
	nameCol, okN := headers["name"]
	firstCol, hasFirst := headers["first_name"]
	lastCol, hasLast := headers["last_name"]
	if !okN && hasFirst {
		nameCol = firstCol
		okN = true
	}
	mobileCol, okM := headers["mobile"]
	identCol, okI := headers["identifier"]
	passCol, hasPass := headers["password"]
	if !okN || !okM || !okI {
		http.Error(w, "سطر اول باید ستون‌های name, mobile, identifier و در صورت نیاز password داشته باشد", http.StatusBadRequest)
		return
	}
	if len(rows) > 501 {
		http.Error(w, "حداکثر ۵۰۰ شرکت‌کننده مجاز است", http.StatusBadRequest)
		return
	}
	type participant struct{ name, mobile, ident, hash, password string }
	items := make([]participant, 0, len(rows)-1)
	seen := map[string]bool{}
	for rowNum, row := range rows[1:] {
		raw := func(i int) string {
			if i >= len(row) {
				return ""
			}
			return row[i]
		}
		get := func(i int) string { return strings.TrimSpace(raw(i)) }
		name := get(nameCol)
		if hasFirst && hasLast && firstCol != lastCol {
			name = strings.TrimSpace(get(firstCol) + " " + get(lastCol))
		}
		mobile, ident := auth.NormalizeMobile(get(mobileCol)), strings.TrimSpace(get(identCol))
		if name == "" && mobile == "" && ident == "" {
			continue
		}
		if len([]rune(name)) < 2 || !auth.ValidMobile(mobile) || len([]rune(ident)) < 3 || len([]rune(ident)) > 64 {
			http.Error(w, fmt.Sprintf("اطلاعات ردیف %d ناقص یا نامعتبر است", rowNum+2), http.StatusBadRequest)
			return
		}
		if seen[mobile] || seen[ident] {
			http.Error(w, fmt.Sprintf("شماره موبایل یا شناسه تکراری در ردیف %d", rowNum+2), http.StatusBadRequest)
			return
		}
		seen[mobile], seen[ident] = true, true
		password := ""
		if hasPass {
			password = raw(passCol)
		}
		if strings.TrimSpace(password) == "" {
			var b [4]byte
			if _, err := rand.Read(b[:]); err != nil {
				http.Error(w, "خطای داخلی", 500)
				return
			}
			password = fmt.Sprintf("%06d", (uint32(b[0])<<24|uint32(b[1])<<16|uint32(b[2])<<8|uint32(b[3]))%1000000)
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			http.Error(w, "خطای داخلی", 500)
			return
		}
		items = append(items, participant{name, mobile, ident, hash, password})
	}
	if len(items) == 0 {
		http.Error(w, "فهرست خالی است", http.StatusBadRequest)
		return
	}
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL)`, id, u.TenantID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return sql.ErrNoRows
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM exam_roster WHERE exam_id=$1 AND tenant_id=$2`, id, u.TenantID); err != nil {
			return err
		}
		for _, p := range items {
			if _, err := tx.ExecContext(ctx, `INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,$3,$4,$5,$6)`, u.TenantID, id, p.name, p.mobile, p.ident, p.hash); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE exams SET settings=CASE WHEN COALESCE(settings->>'access_mode','open')='open' THEN jsonb_set(COALESCE(settings,'{}'::jsonb),'{access_mode}','"password"'::jsonb,true) ELSE settings END WHERE id=$1 AND tenant_id=$2`, id, u.TenantID)
		return err
	})
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "آزمون پیدا نشد", 404)
		} else {
			a.Log.Error("ذخیره فهرست آزمون ناموفق", "err", err)
			http.Error(w, "ذخیره فهرست ناموفق بود؛ فهرست قبلی حفظ شده است", 500)
		}
		return
	}
	var output bytes.Buffer
	writer := csv.NewWriter(&output)
	_ = writer.Write([]string{"name", "mobile", "identifier", "password"})
	for _, p := range items {
		_ = writer.Write([]string{p.name, p.mobile, p.ident, p.password})
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		http.Error(w, "ساخت فایل اطلاعات ورود ناموفق بود", 500)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=exam-%d-credentials.csv", id))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	_, _ = w.Write(output.Bytes())
}

func normalizeHeader(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(" ", "_", "-", "_").Replace(s)
	s = strings.NewReplacer("نام_و_نام_خانوادگی", "name", "نام_خانوادگی", "last_name", "نام", "first_name", "موبایل", "mobile", "تلفن", "mobile", "شماره_موبایل", "mobile", "کد_ملی", "identifier", "شناسه", "identifier", "رمز_عبور", "password", "رمز", "password").Replace(s)
	return s
}
