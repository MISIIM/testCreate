package panel

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/lib/pq"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

type groupMessage string

func (e groupMessage) Error() string { return string(e) }
func groupError(s string) error      { return groupMessage(s) }
func groupPublicError(err error) string {
	var message groupMessage
	if errors.As(err, &message) {
		return string(message)
	}
	for _, known := range []error{errGroupReview, errGroupConflict, errGroupFull, errExamStarted, errGroupAttempt} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "گروه، آزمون یا فرد پیدا نشد."
	}
	return "عملیات انجام نشد. دوباره تلاش کنید یا با پشتیبانی تماس بگیرید."
}

type groupItem struct {
	ID     int64
	Name   string
	Count  int
	Legacy bool
}
type groupLegacyLogin struct{ Exam, Name, Identifier string }
type groupPerson struct {
	LegacyLogins             []groupLegacyLogin
	GroupNames               []string
	GroupsVersion            string
	ID                       int64
	Name, Mobile, Identifier string
	Review                   bool
}
type groupExam struct {
	ID                int64
	Title, Status     string
	Attached, Started bool
}
type groupsPageData struct {
	Groups                          []groupItem
	People                          []groupPerson
	Exams                           []groupExam
	Selected                        int64
	SelectedName, Error, Message    string
	ExamsVersion                    string
	Search, Sort                    string
	Total, Page, Pages, First, Last int
	PrevURL, NextURL                string
}

func groupLocation(id int64, key, message string) string {
	v := url.Values{}
	if id > 0 {
		v.Set("group", strconv.FormatInt(id, 10))
	}
	if message != "" {
		v.Set(key, message)
	}
	if len(v) == 0 {
		return "/app/participants"
	}
	return "/app/participants?" + v.Encode()
}
func groupReturnLocation(id int64, r *http.Request) string {
	if id <= 0 {
		return groupLocation(id, "", "")
	}
	v := url.Values{"group": {strconv.FormatInt(id, 10)}}
	q := strings.TrimSpace(r.FormValue("return_q"))
	if len([]rune(q)) > 100 {
		q = string([]rune(q)[:100])
	}
	if q != "" {
		v.Set("q", q)
	}
	sort := r.FormValue("return_sort")
	if sort == "name" || sort == "newest" || sort == "oldest" {
		v.Set("sort", sort)
	}
	page, e := strconv.Atoi(r.FormValue("return_page"))
	if e == nil && page > 0 {
		v.Set("page", strconv.Itoa(page))
	}
	return "/app/participants?" + v.Encode()
}
func (a *App) groupRedirect(w http.ResponseWriter, r *http.Request, id int64, err error) {
	location := groupReturnLocation(id, r)
	key, message := "ok", "تغییرات ذخیره شد."
	if err != nil {
		a.Log.Warn("group operation failed", "error_type", fmt.Sprintf("%T", err))
		key, message = "err", groupPublicError(err)
	}
	separator := "?"
	if strings.Contains(location, "?") {
		separator = "&"
	}
	http.Redirect(w, r, location+separator+url.Values{key: {message}}.Encode(), http.StatusSeeOther)
}
func (a *App) groupTx(ctx context.Context, u *auth.User, fn func(context.Context, *sql.Tx) error) error {
	return a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		if err := migrateLegacyGroups(ctx, tx, u.TenantID); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}
func validGroup(ctx context.Context, tx *sql.Tx, tenant, id int64) error {
	var found int64
	return tx.QueryRowContext(ctx, `SELECT id FROM participant_groups WHERE id=$1 AND tenant_id=$2`, id, tenant).Scan(&found)
}

func normalizeGroupSearch(s string) string {
	return strings.ToLower(strings.NewReplacer("۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4", "۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9", "٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4", "٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9", "ي", "ی", "ك", "ک").Replace(s))
}

func (a *App) Groups(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	selected, _ := strconv.ParseInt(r.URL.Query().Get("group"), 10, 64)
	d := groupsPageData{Selected: selected, Error: r.URL.Query().Get("err"), Message: r.URL.Query().Get("ok")}
	d.Search = strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(d.Search)) > 100 {
		d.Search = string([]rune(d.Search)[:100])
	}
	d.Sort = r.URL.Query().Get("sort")
	if d.Sort != "newest" && d.Sort != "oldest" {
		d.Sort = "name"
	}
	d.Page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	if d.Page < 1 {
		d.Page = 1
	}
	err := a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT g.id,g.name,(SELECT count(*) FROM participant_group_members m WHERE m.group_id=g.id AND m.tenant_id=g.tenant_id),g.legacy_exam_id IS NOT NULL FROM participant_groups g WHERE g.tenant_id=$1 ORDER BY g.created_at DESC,g.id DESC`, u.TenantID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var g groupItem
			if err := rows.Scan(&g.ID, &g.Name, &g.Count, &g.Legacy); err != nil {
				rows.Close()
				return err
			}
			d.Groups = append(d.Groups, g)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if d.Selected == 0 && len(d.Groups) > 0 {
			d.Selected = d.Groups[0].ID
		}
		for _, g := range d.Groups {
			if g.ID == d.Selected {
				d.SelectedName = g.Name
				break
			}
		}
		if d.SelectedName == "" {
			d.Selected = 0
			return nil
		}
		search := normalizeGroupSearch(d.Search)
		search = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search)
		where := ` FROM participant_group_members m JOIN participant_profiles p ON p.id=m.participant_id AND p.tenant_id=m.tenant_id WHERE m.tenant_id=$1 AND m.group_id=$2 AND ($3='' OR lower(translate(p.full_name || ' ' || p.mobile || ' ' || COALESCE(p.identifier,''),'۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩يك','01234567890123456789یک')) LIKE '%' || $3 || '%' ESCAPE '\')`
		if err = tx.QueryRowContext(ctx, `SELECT count(*)`+where, u.TenantID, d.Selected, search).Scan(&d.Total); err != nil {
			return err
		}
		d.Pages = (d.Total + 14) / 15
		if d.Pages < 1 {
			d.Pages = 1
		}
		if d.Page > d.Pages {
			d.Page = d.Pages
		}
		if d.Total > 0 {
			d.First = (d.Page-1)*15 + 1
			d.Last = d.Page * 15
			if d.Last > d.Total {
				d.Last = d.Total
			}
		}
		order := `p.full_name,p.mobile,p.id`
		if d.Sort == "newest" {
			order = `m.created_at DESC,m.participant_id DESC`
		}
		if d.Sort == "oldest" {
			order = `m.created_at,m.participant_id`
		}
		pageURL := func(page int) string {
			v := url.Values{"group": {strconv.FormatInt(d.Selected, 10)}, "sort": {d.Sort}, "page": {strconv.Itoa(page)}}
			if d.Search != "" {
				v.Set("q", d.Search)
			}
			return "/app/participants?" + v.Encode()
		}
		if d.Page > 1 {
			d.PrevURL = pageURL(d.Page - 1)
		}
		if d.Page < d.Pages {
			d.NextURL = pageURL(d.Page + 1)
		}
		rows, err = tx.QueryContext(ctx, `SELECT p.id,p.full_name,p.mobile,COALESCE(p.identifier,''),p.needs_review`+where+` ORDER BY `+order+` LIMIT 15 OFFSET $4`, u.TenantID, d.Selected, search, (d.Page-1)*15)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p groupPerson
			if err := rows.Scan(&p.ID, &p.Name, &p.Mobile, &p.Identifier, &p.Review); err != nil {
				rows.Close()
				return err
			}
			d.People = append(d.People, p)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		byPerson := make(map[int64]int, len(d.People))
		for i := range d.People {
			byPerson[d.People[i].ID] = i
		}
		ids := make([]int64, 0, len(d.People))
		for _, p := range d.People {
			ids = append(ids, p.ID)
		}
		rows, err = tx.QueryContext(ctx, `SELECT m.participant_id,g.id,g.name FROM participant_group_members m JOIN participant_groups g ON g.id=m.group_id AND g.tenant_id=m.tenant_id WHERE m.tenant_id=$1 AND m.participant_id=ANY($2) ORDER BY g.id`, u.TenantID, pq.Array(ids))
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, groupID int64
			var name string
			if err = rows.Scan(&id, &groupID, &name); err != nil {
				rows.Close()
				return err
			}
			if i, ok := byPerson[id]; ok {
				d.People[i].GroupNames = append(d.People[i].GroupNames, name)
				d.People[i].GroupsVersion += fmt.Sprintf("%d,", groupID)
			}
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		// Show the old identifiers and names, never password hashes. This lets
		// the organizer investigate ambiguous profiles before choosing a new
		// shared login without modifying any of the historical logins.
		byID := make(map[int64]int, len(d.People))
		for i := range d.People {
			byID[d.People[i].ID] = i
		}
		rows, err = tx.QueryContext(ctx, `SELECT p.id,e.title,r.full_name,r.identifier FROM participant_group_members m JOIN participant_profiles p ON p.id=m.participant_id AND p.tenant_id=m.tenant_id JOIN exam_roster r ON r.group_participant_id=p.id AND r.tenant_id=p.tenant_id AND r.legacy_credential JOIN exams e ON e.id=r.exam_id AND e.tenant_id=r.tenant_id WHERE m.tenant_id=$1 AND m.group_id=$2 AND p.id=ANY($3) AND p.needs_review ORDER BY p.id,e.id LIMIT 10000`, u.TenantID, d.Selected, pq.Array(ids))
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var login groupLegacyLogin
			if err := rows.Scan(&id, &login.Exam, &login.Name, &login.Identifier); err != nil {
				rows.Close()
				return err
			}
			if i, ok := byID[id]; ok {
				d.People[i].LegacyLogins = append(d.People[i].LegacyLogins, login)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		rows, err = tx.QueryContext(ctx, `SELECT e.id,e.title,e.status,EXISTS(SELECT 1 FROM exam_participant_groups x WHERE x.tenant_id=e.tenant_id AND x.exam_id=e.id AND x.group_id=$2),e.starts_at<=now() FROM exams e WHERE e.tenant_id=$1 AND e.deleted_at IS NULL ORDER BY e.created_at DESC`, u.TenantID, d.Selected)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e groupExam
			if err := rows.Scan(&e.ID, &e.Title, &e.Status, &e.Attached, &e.Started); err != nil {
				return err
			}
			d.Exams = append(d.Exams, e)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		var errVersion error
		d.ExamsVersion, errVersion = relatedIDs(ctx, tx, `SELECT eg.exam_id FROM exam_participant_groups eg JOIN exams e ON e.id=eg.exam_id AND e.tenant_id=eg.tenant_id WHERE eg.tenant_id=$1 AND eg.group_id=$2 AND e.deleted_at IS NULL ORDER BY eg.exam_id`, u.TenantID, d.Selected)
		return errVersion
	})
	if err != nil {
		a.Log.Error("Failed to read groups", "err", err)
		a.fail(w, r, 500, "خواندن گروه‌ها ناموفق بود.")
		return
	}
	a.render(w, r, "panel", "groups", "گروه‌های شرکت‌کنندگان — OmegaForm", "مدیریت گروه‌ها و اتصال آن‌ها به آزمون‌ها", d)
}
func (a *App) CreateGroup(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if len([]rune(name)) < 2 || len([]rune(name)) > 120 {
		a.groupRedirect(w, r, 0, groupError("نام گروه باید بین ۲ تا ۱۲۰ نویسه باشد"))
		return
	}
	var id int64
	err := a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `INSERT INTO participant_groups(tenant_id,name) VALUES($1,$2) RETURNING id`, u.TenantID, name).Scan(&id)
	})
	a.groupRedirect(w, r, id, err)
}

func relatedIDs(ctx context.Context, tx *sql.Tx, query string, tenant, id int64) (string, error) {
	rows, err := tx.QueryContext(ctx, query, tenant, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var result string
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			return "", err
		}
		result += fmt.Sprintf("%d,", n)
	}
	return result, rows.Err()
}

// RenameGroup and DeleteGroup use the tenant lock and never delete profiles or attempts.
func (a *App) RenameGroup(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	gid, err := groupID(r)
	name := strings.TrimSpace(r.FormValue("name"))
	if err != nil || len([]rune(name)) < 2 || len([]rune(name)) > 120 {
		a.groupRedirect(w, r, gid, groupError("نام گروه باید بین ۲ تا ۱۲۰ نویسه باشد"))
		return
	}
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, `UPDATE participant_groups SET name=$3 WHERE tenant_id=$1 AND id=$2`, u.TenantID, gid, name)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return sql.ErrNoRows
		}
		return nil
	})
	a.groupRedirect(w, r, gid, err)
}
func deleteGroup(ctx context.Context, tx *sql.Tx, tenant, gid int64) error {
	if err := validGroup(ctx, tx, tenant, gid); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id FROM exam_participant_groups eg JOIN exams e ON e.id=eg.exam_id AND e.tenant_id=eg.tenant_id WHERE eg.tenant_id=$1 AND eg.group_id=$2 AND e.deleted_at IS NULL AND e.starts_at>clock_timestamp() ORDER BY e.id`, tenant, gid)
	if err != nil {
		return err
	}
	var exams []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		exams = append(exams, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if _, err = tx.ExecContext(ctx, `DELETE FROM participant_groups WHERE tenant_id=$1 AND id=$2`, tenant, gid); err != nil {
		return err
	}
	for _, id := range exams {
		if err = syncGroupExam(ctx, tx, tenant, id, false); err != nil {
			return err
		}
	}
	return nil
}
func (a *App) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	gid, err := groupID(r)
	if err != nil || r.FormValue("confirm") != "on" {
		a.groupRedirect(w, r, gid, groupError("برای حذف گروه تأیید پیامدهای آن لازم است"))
		return
	}
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		version, e := relatedIDs(ctx, tx, `SELECT eg.exam_id FROM exam_participant_groups eg JOIN exams e ON e.id=eg.exam_id AND e.tenant_id=eg.tenant_id WHERE eg.tenant_id=$1 AND eg.group_id=$2 AND e.deleted_at IS NULL ORDER BY eg.exam_id`, u.TenantID, gid)
		if e != nil {
			return e
		}
		if version != r.FormValue("exams_version") {
			return groupError("آزمون‌های متصل تغییر کرده‌اند؛ صفحه را دوباره بررسی کنید")
		}
		return deleteGroup(ctx, tx, u.TenantID, gid)
	})
	if err != nil {
		a.groupRedirect(w, r, gid, err)
		return
	}
	a.groupRedirect(w, r, 0, nil)
}

// EditGroupPerson changes a shared profile, preserving its credentials. A
// duplicate mobile is not silently merged, and all future exams sync atomically.
func editGroupPerson(ctx context.Context, tx *sql.Tx, tenant, gid, pid int64, name, mobile string) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM participant_profiles WHERE tenant_id=$1 AND mobile=$2 AND id<>$3)`, tenant, mobile, pid).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return groupError("این موبایل متعلق به حساب دیگری است؛ ادغام خودکار انجام نشد")
	}
	var hasAttempt bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM exam_roster r JOIN exams e ON e.id=r.exam_id AND e.tenant_id=r.tenant_id JOIN attempts a ON a.exam_id=r.exam_id AND a.tenant_id=r.tenant_id AND a.participant_identifier=r.identifier WHERE r.tenant_id=$1 AND r.group_participant_id=$2 AND NOT r.legacy_credential AND e.deleted_at IS NULL AND e.starts_at>clock_timestamp())`, tenant, pid).Scan(&hasAttempt); err != nil {
		return err
	}
	if hasAttempt {
		return errGroupAttempt
	}
	res, err := tx.ExecContext(ctx, `UPDATE participant_profiles p SET full_name=$3,mobile=$4 WHERE tenant_id=$1 AND id=$2 AND EXISTS(SELECT 1 FROM participant_group_members m WHERE m.tenant_id=p.tenant_id AND m.participant_id=p.id AND m.group_id=$5)`, tenant, pid, name, mobile, gid)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	rows, err := tx.QueryContext(ctx, `SELECT group_id FROM participant_group_members WHERE tenant_id=$1 AND participant_id=$2 ORDER BY group_id`, tenant, pid)
	if err != nil {
		return err
	}
	var groups []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		groups = append(groups, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range groups {
		if err = syncGroupUpcoming(ctx, tx, tenant, id); err != nil {
			return err
		}
	}
	return nil
}
func (a *App) EditGroupPerson(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	gid, err := groupID(r)
	pid, _ := strconv.ParseInt(r.FormValue("person"), 10, 64)
	name := strings.TrimSpace(r.FormValue("name"))
	mobile := auth.NormalizeMobile(r.FormValue("mobile"))
	if err != nil || pid <= 0 || len([]rune(name)) < 2 || len([]rune(name)) > 100 || !auth.ValidMobile(mobile) || r.FormValue("confirm") != "on" {
		a.groupRedirect(w, r, gid, groupError("نام و موبایل معتبر و تأیید تغییر حساب مشترک لازم است"))
		return
	}
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		version, e := relatedIDs(ctx, tx, `SELECT group_id FROM participant_group_members WHERE tenant_id=$1 AND participant_id=$2 ORDER BY group_id`, u.TenantID, pid)
		if e != nil {
			return e
		}
		if version != r.FormValue("groups_version") {
			return groupError("گروه‌های این فرد تغییر کرده‌اند؛ صفحه را دوباره بررسی کنید")
		}
		var oldName, oldMobile string
		e = tx.QueryRowContext(ctx, `SELECT full_name,mobile FROM participant_profiles WHERE tenant_id=$1 AND id=$2`, u.TenantID, pid).Scan(&oldName, &oldMobile)
		if e != nil {
			return e
		}
		if oldName != r.FormValue("old_name") || oldMobile != r.FormValue("old_mobile") {
			return groupError("اطلاعات این فرد تغییر کرده است؛ صفحه را دوباره بررسی کنید")
		}
		return editGroupPerson(ctx, tx, u.TenantID, gid, pid, name, mobile)
	})
	a.groupRedirect(w, r, gid, err)
}
func groupID(r *http.Request) (int64, error) {
	id, e := strconv.ParseInt(r.FormValue("group"), 10, 64)
	if e != nil || id <= 0 {
		return 0, groupError("گروه نامعتبر است")
	}
	return id, nil
}

// addProfile reuses an existing mobile without changing its credentials.
func addProfile(ctx context.Context, tx *sql.Tx, tenantID, groupID int64, name, mobile, identifier, hash string) (bool, error) {
	if err := validGroup(ctx, tx, tenantID, groupID); err != nil {
		return false, err
	}
	var id int64
	var oldIdentifier sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT id,identifier FROM participant_profiles WHERE tenant_id=$1 AND mobile=$2`, tenantID, mobile).Scan(&id, &oldIdentifier)
	created := false
	if errors.Is(err, sql.ErrNoRows) {
		if identifier == "" || hash == "" {
			return false, groupError("برای فرد جدید نام کاربری و رمز لازم است")
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,$3,$4,$5) RETURNING id`, tenantID, name, mobile, identifier, hash).Scan(&id)
		created = true
	} else if err == nil && identifier != "" && oldIdentifier.Valid && oldIdentifier.String != identifier {
		return false, groupError("این موبایل قبلاً با نام کاربری دیگری ثبت شده است؛ اطلاعات موجود تغییر نکرد")
	}
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO participant_group_members(tenant_id,group_id,participant_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, tenantID, groupID, id); err != nil {
		return false, err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM participant_group_members WHERE tenant_id=$1 AND group_id=$2`, tenantID, groupID).Scan(&count); err != nil {
		return false, err
	}
	if count > rosterMaxRows {
		return false, errGroupFull
	}
	return created, nil
}
func (a *App) AddGroupPerson(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	id, err := groupID(r)
	if err != nil {
		a.groupRedirect(w, r, 0, err)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	mobile := auth.NormalizeMobile(r.FormValue("mobile"))
	ident := strings.TrimSpace(r.FormValue("username"))
	pw := r.FormValue("password")
	if len([]rune(name)) < 2 || len([]rune(name)) > 100 || !auth.ValidMobile(mobile) || len([]rune(ident)) < 3 || len([]rune(ident)) > 64 || len([]rune(pw)) > 128 {
		a.groupRedirect(w, r, id, groupError("نام، موبایل یا نام کاربری معتبر نیست"))
		return
	}
	supplied := strings.TrimSpace(pw) != ""
	if !supplied {
		pw, err = randomRosterPassword()
		if err != nil {
			a.groupRedirect(w, r, id, err)
			return
		}
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		a.groupRedirect(w, r, id, err)
		return
	}
	created := false
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		if supplied {
			var oldHash sql.NullString
			var review bool
			e := tx.QueryRowContext(ctx, `SELECT password_hash,needs_review FROM participant_profiles WHERE tenant_id=$1 AND mobile=$2`, u.TenantID, mobile).Scan(&oldHash, &review)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if e == nil && (!oldHash.Valid || review || !auth.VerifyPassword(oldHash.String, pw)) {
				return groupError("رمز واردشده با اطلاعات فرد موجود همخوان نیست یا به بررسی نیاز دارد؛ اطلاعات قبلی تغییر نکرد")
			}
		}
		var e error
		created, e = addProfile(ctx, tx, u.TenantID, id, name, mobile, ident, hash)
		if e != nil {
			return e
		}
		return syncGroupUpcoming(ctx, tx, u.TenantID, id)
	})
	if err != nil {
		a.groupRedirect(w, r, id, err)
		return
	}
	if created {
		writeGroupCredentials(w, [][]string{{name, mobile, ident, pw}})
		return
	}
	a.groupRedirect(w, r, id, nil)
}
func (a *App) RemoveGroupPerson(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	id, err := groupID(r)
	pid, _ := strconv.ParseInt(r.FormValue("person"), 10, 64)
	if err != nil || pid <= 0 {
		a.groupRedirect(w, r, id, groupError("عضویت نامعتبر است"))
		return
	}
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		if err := validGroup(ctx, tx, u.TenantID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM participant_group_members WHERE tenant_id=$1 AND group_id=$2 AND participant_id=$3`, u.TenantID, id, pid); err != nil {
			return err
		}
		return syncGroupUpcoming(ctx, tx, u.TenantID, id)
	})
	a.groupRedirect(w, r, id, err)
}
func (a *App) ResolveGroupPerson(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	id, err := groupID(r)
	pid, _ := strconv.ParseInt(r.FormValue("person"), 10, 64)
	ident := strings.TrimSpace(r.FormValue("username"))
	pw := r.FormValue("password")
	if err != nil || pid <= 0 || len([]rune(ident)) < 3 || len([]rune(ident)) > 64 || auth.ValidatePassword(pw) != "" {
		a.groupRedirect(w, r, id, groupError("نام کاربری و رمز معتبر (حداقل ۸ نویسه) وارد کنید"))
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		a.groupRedirect(w, r, id, err)
		return
	}
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE participant_profiles p SET identifier=$3,password_hash=$4,needs_review=false WHERE p.tenant_id=$1 AND p.id=$2 AND EXISTS(SELECT 1 FROM participant_group_members m WHERE m.tenant_id=p.tenant_id AND m.participant_id=p.id AND m.group_id=$5)`, u.TenantID, pid, ident, hash, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return sql.ErrNoRows
		}
		rows, err := tx.QueryContext(ctx, `SELECT group_id FROM participant_group_members WHERE tenant_id=$1 AND participant_id=$2 ORDER BY group_id`, u.TenantID, pid)
		if err != nil {
			return err
		}
		var gids []int64
		for rows.Next() {
			var g int64
			if err := rows.Scan(&g); err != nil {
				rows.Close()
				return err
			}
			gids = append(gids, g)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, g := range gids {
			if err := syncGroupUpcoming(ctx, tx, u.TenantID, g); err != nil {
				return err
			}
		}
		return nil
	})
	a.groupRedirect(w, r, id, err)
}
func (a *App) GroupExam(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	gid, err := groupID(r)
	eid, _ := strconv.ParseInt(r.FormValue("exam"), 10, 64)
	action := r.FormValue("action")
	// Only the explicit sync action can override the started-exam freeze.
	force := action == "sync" && r.FormValue("force") == "on"
	if (err != nil && action != "sync") || eid <= 0 || (action != "attach" && action != "detach" && action != "sync") {
		a.groupRedirect(w, r, gid, groupError("درخواست نامعتبر است"))
		return
	}
	var groupName string
	var examStarted bool
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		if action == "detach" && r.FormValue("confirm_detach") != "on" {
			return groupError("برای قطع اتصال، تأیید پیامدها لازم است")
		}
		if action != "sync" {
			if err := validGroup(ctx, tx, u.TenantID, gid); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, `SELECT name FROM participant_groups WHERE tenant_id=$1 AND id=$2`, u.TenantID, gid).Scan(&groupName); err != nil {
				return err
			}
		}
		var started bool
		var accessMode string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(settings->>'access_mode','') FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, eid, u.TenantID).Scan(&accessMode); err != nil {
			return err
		}
		// Read the clock only after acquiring the exam lock: it may have taken
		// enough time to wait for another operation to cross the start boundary.
		if err := tx.QueryRowContext(ctx, `SELECT starts_at<=clock_timestamp() FROM exams WHERE id=$1 AND tenant_id=$2`, eid, u.TenantID).Scan(&started); err != nil {
			return err
		}
		examStarted = started
		// If the page crossed the start boundary, the displayed effects are no
		// longer accurate. Ask the manager to review the fresh state first.
		if seen := r.FormValue("seen_started"); seen != "" && ((seen != "0" && seen != "1") || (seen == "1") != started) {
			return groupError("وضعیت زمان شروع تغییر کرده است؛ صفحه را بررسی و دوباره اقدام کنید")
		}
		// Require explicit consent for operations that would change open access
		// to password access. The decision is made under the tenant and exam locks.
		if accessMode != "password" {
			willRestrict := action == "attach" && !started
			if action == "detach" && !started {
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM exam_participant_groups WHERE tenant_id=$1 AND exam_id=$2 AND group_id<>$3)`, u.TenantID, eid, gid).Scan(&willRestrict); err != nil {
					return err
				}
			}
			if action == "sync" && force {
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM exam_participant_groups WHERE tenant_id=$1 AND exam_id=$2)`, u.TenantID, eid).Scan(&willRestrict); err != nil {
					return err
				}
			}
			if willRestrict && r.FormValue("confirm_access") != "on" {
				return groupError("برای تغییر دسترسی آزاد به ورود با مشخصات، ابتدا پیامدها را بررسی و تأیید کنید")
			}
		}
		switch action {
		case "attach":
			if _, err := tx.ExecContext(ctx, `INSERT INTO exam_participant_groups(tenant_id,exam_id,group_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, u.TenantID, eid, gid); err != nil {
				return err
			}
		case "detach":
			if _, err := tx.ExecContext(ctx, `DELETE FROM exam_participant_groups WHERE tenant_id=$1 AND exam_id=$2 AND group_id=$3`, u.TenantID, eid, gid); err != nil {
				return err
			}
		case "sync":
			if !force {
				return groupError("برای آزمون شروع‌شده، تأیید همگام‌سازی دستی لازم است")
			}
		}
		if started && !force {
			return nil
		}
		if err := syncGroupExam(ctx, tx, u.TenantID, eid, force); err != nil {
			return err
		}
		if !started && !force {
			var nowStarted bool
			if err := tx.QueryRowContext(ctx, `SELECT starts_at<=clock_timestamp() FROM exams WHERE id=$1 AND tenant_id=$2`, eid, u.TenantID).Scan(&nowStarted); err != nil {
				return err
			}
			if nowStarted {
				return errExamStarted
			}
		}
		return nil
	})
	if r.FormValue("return_to") == "exam" {
		values := url.Values{"q": {r.FormValue("roster_q")}, "sort": {r.FormValue("roster_sort")}, "page": {r.FormValue("roster_page")},
			"group_q": {r.FormValue("group_q")}, "group_page": {r.FormValue("group_page")},
			"exam_q": {r.FormValue("exam_q")}, "exam_page": {r.FormValue("exam_page")}}
		location := participantListURL(eid, parseParticipantFilters(values))
		v := url.Values{}
		if err != nil {
			a.Log.Warn("Group exam operation failed", "error_type", fmt.Sprintf("%T", err))
			message := connectionOperationErrorMessage(err, action)
			v.Set("err", message)
		} else {
			message := "فهرست آزمون همگام شد."
			if action == "attach" {
				message = "گروه «" + groupName + "» به آزمون متصل شد."
			} else if action == "detach" {
				message = "اتصال گروه «" + groupName + "» قطع شد."
			}
			if examStarted && action != "sync" {
				message += " فهرست و دسترسی آزمون خودکار تغییر نکرده‌اند؛ وضعیت و همگام‌سازی را بررسی کنید."
			}
			v.Set("ok", message)
		}
		http.Redirect(w, r, location+"&"+v.Encode(), http.StatusSeeOther)
		return
	}
	a.groupRedirect(w, r, gid, err)
}

// Only errors produced by validation inside the transaction prove rollback.
// Other failures, including a lost COMMIT response, have an uncertain outcome.
func connectionOperationErrorMessage(err error, action string) string {
	var public groupMessage
	known := errors.As(err, &public) || errors.Is(err, sql.ErrNoRows)
	for _, e := range []error{errGroupReview, errGroupConflict, errGroupFull, errExamStarted, errGroupAttempt} {
		known = known || errors.Is(err, e)
	}
	if !known {
		return "نتیجه عملیات مشخص نیست؛ پیش از تلاش دوباره صفحه را بازخوانی و وضعیت را بررسی کنید."
	}
	message := groupPublicError(err)
	if action == "sync" {
		return message + " همگام‌سازی انجام نشد؛ تغییرات قبلی اتصال گروه‌ها حفظ شده‌اند."
	}
	return message + " این درخواست تغییری ثبت نکرد."
}

func writeGroupCredentials(w http.ResponseWriter, records [][]string) {
	var b bytes.Buffer
	c := csv.NewWriter(&b)
	_ = c.Write([]string{"name", "mobile", "username", "password"})
	for _, row := range records {
		clean := make([]string, len(row))
		for i, v := range row {
			clean[i] = csvSafeCell(v)
		}
		_ = c.Write(clean)
	}
	c.Flush()
	if c.Error() != nil {
		http.Error(w, "ساخت خروجی ناموفق بود", 500)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="group-credentials.csv"`)
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte{0xef, 0xbb, 0xbf})
	_, _ = w.Write(b.Bytes())
}
