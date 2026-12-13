package panel

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/xlsxread"
)

type groupPreviewData struct {
	GroupID                 int64
	GroupName, Token, Error string
	Headers                 []rosterHeader
	SelectedCol             int
	Rows                    []rosterPreviewRow
	Errors                  int
	Reviewed                bool
}

func (a *App) showGroupPreview(w http.ResponseWriter, r *http.Request, d *rosterDraft, message string) {
	data := groupPreviewData{GroupID: d.ExamID, Token: d.Token, SelectedCol: d.SelectedCol, Rows: d.Preview, Errors: d.Errors, Reviewed: d.Reviewed, Error: message}
	for _, h := range d.Headers {
		if rosterLoginColumn(d, h.Index) {
			data.Headers = append(data.Headers, h)
		}
	}
	u := auth.From(r.Context())
	_ = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT name FROM participant_groups WHERE id=$1 AND tenant_id=$2`, d.ExamID, u.TenantID).Scan(&data.GroupName)
	})
	a.render(w, r, "panel", "group_preview", "پیش‌نمایش گروه — OmegaForm", "بررسی فهرست پیش از ثبت", data)
}
func (a *App) PreviewGroupImport(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		http.Error(w, "فایل نامعتبر یا بزرگ‌تر از ۱۲ مگابایت است", 400)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	gid, err := groupID(r)
	if err != nil {
		a.groupRedirect(w, r, 0, err)
		return
	}
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error { return validGroup(ctx, tx, u.TenantID, gid) })
	if err != nil {
		a.groupRedirect(w, r, gid, err)
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		a.groupRedirect(w, r, gid, groupError("فایل XLSX را انتخاب کنید"))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (12<<20)+1))
	if err != nil || len(data) > 12<<20 {
		a.groupRedirect(w, r, gid, groupError("فایل بیش از حد بزرگ است"))
		return
	}
	rows, err := xlsxread.Read(data, rosterMaxRows+1)
	if err != nil || len(rows) < 2 {
		a.groupRedirect(w, r, gid, groupError("فایل XLSX معتبر با حداکثر ۵۰۰ نفر وارد کنید"))
		return
	}
	d, err := makeRosterDraft(rows, u.TenantID, u.ID, gid)
	if err != nil {
		a.groupRedirect(w, r, gid, err)
		return
	}
	if !saveRosterDraft(d) {
		http.Error(w, "ظرفیت پیش‌نمایش پر است؛ دوباره تلاش کنید", 503)
		return
	}
	col := defaultRosterLoginColumn(d)
	msg := ""
	if col >= 0 {
		reviewRosterDraft(d, col)
	} else {
		msg = "ستون نام کاربری را انتخاب کنید"
	}
	a.showGroupPreview(w, r, d, msg)
}
func (a *App) ReviewGroupImport(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	gid, err := groupID(r)
	if err != nil {
		a.groupRedirect(w, r, 0, err)
		return
	}
	d := getRosterDraft(r.FormValue("draft"), u, gid)
	if d == nil {
		http.Error(w, "پیش‌نمایش منقضی شده است", 410)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !rosterDraftActive(d) {
		http.Error(w, "پیش‌نمایش منقضی شده است", 410)
		return
	}
	col, err := strconv.Atoi(r.FormValue("login_column"))
	if err != nil {
		a.showGroupPreview(w, r, d, "ستون نام کاربری نامعتبر است")
		return
	}
	reviewRosterDraft(d, col)
	d.Reviewed = true
	a.showGroupPreview(w, r, d, "")
}
func (a *App) CommitGroupImport(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	gid, err := groupID(r)
	if err != nil {
		a.groupRedirect(w, r, 0, err)
		return
	}
	d := getRosterDraft(r.FormValue("draft"), u, gid)
	if d == nil {
		http.Error(w, "پیش‌نمایش منقضی شده است", 410)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !rosterDraftActive(d) {
		http.Error(w, "پیش‌نمایش منقضی شده است", 410)
		return
	}
	col, err := strconv.Atoi(r.FormValue("login_column"))
	if err != nil || !d.Reviewed || d.SelectedCol != col {
		a.showGroupPreview(w, r, d, "ابتدا ستون را بررسی و تأیید کنید")
		return
	}
	reviewRosterDraft(d, col)
	if d.Errors > 0 {
		a.showGroupPreview(w, r, d, "خطاهای فایل را اصلاح کنید")
		return
	}
	type item struct {
		name, mobile, ident, pw, hash string
		supplied                      bool
	}
	items := make([]item, 0, len(d.Rows))
	for _, row := range d.Rows {
		get := func(i int) string {
			if i < 0 || i >= len(row.Values) {
				return ""
			}
			return strings.TrimSpace(row.Values[i])
		}
		name := get(d.NameCol)
		if d.HasFirst {
			name = strings.TrimSpace(get(d.FirstCol) + " " + get(d.LastCol))
		}
		p := item{name: name, mobile: auth.NormalizeMobile(get(d.MobileCol)), ident: get(col)}
		if d.HasPassword {
			p.pw = get(d.PasswordCol)
			p.supplied = p.pw != ""
		}
		if p.pw == "" {
			p.pw, err = randomRosterPassword()
			if err != nil {
				a.showGroupPreview(w, r, d, "ساخت رمز ناموفق بود")
				return
			}
		}
		p.hash, err = auth.HashPassword(p.pw)
		if err != nil {
			a.showGroupPreview(w, r, d, "درهم‌سازی رمز ناموفق بود")
			return
		}
		items = append(items, p)
	}
	var credentials [][]string
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		if err := validGroup(ctx, tx, u.TenantID, gid); err != nil {
			return err
		}
		for _, p := range items {
			var oldHash sql.NullString
			var review bool
			e := tx.QueryRowContext(ctx, `SELECT password_hash,needs_review FROM participant_profiles WHERE tenant_id=$1 AND mobile=$2`, u.TenantID, p.mobile).Scan(&oldHash, &review)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if e == nil && p.supplied && (!oldHash.Valid || review || !auth.VerifyPassword(oldHash.String, p.pw)) {
				return groupError("رمز فایل با اطلاعات فرد موجود همخوان نیست یا به بررسی نیاز دارد؛ اطلاعات قبلی تغییر نکرد")
			}
			created, e := addProfile(ctx, tx, u.TenantID, gid, p.name, p.mobile, p.ident, p.hash)
			if e != nil {
				return e
			}
			if created {
				credentials = append(credentials, []string{p.name, p.mobile, p.ident, p.pw})
			}
		}
		return syncGroupUpcoming(ctx, tx, u.TenantID, gid)
	})
	if err != nil {
		a.showGroupPreview(w, r, d, groupPublicError(err))
		return
	}
	rosterDrafts.Lock()
	delete(rosterDrafts.items, d.Token)
	rosterDrafts.Unlock()
	if len(credentials) > 0 {
		writeGroupCredentials(w, credentials)
		return
	}
	a.groupRedirect(w, r, gid, nil)
}
