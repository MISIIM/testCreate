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
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

var errParticipantLimit = errors.New("participant roster limit reached")
var errPlanParticipantLimit = errors.New("plan participant limit reached")

type participantExamOption struct {
	ID         int64
	Title      string
	Status     string
	AccessMode string
	Count      int
	Started    bool
	URL        string
}
type participantEntry struct {
	Name     string
	Mobile   string
	Username string
	Created  string
}
type rosterPageLink struct {
	Number  int
	URL     string
	Current bool
}

type rosterFilter struct {
	Search, Sort string
	Page         int
}

func parseRosterFilter(values url.Values) rosterFilter {
	f := rosterFilter{Search: strings.TrimSpace(values.Get("q")), Sort: values.Get("sort")}
	if len([]rune(f.Search)) > 100 {
		f.Search = string([]rune(f.Search)[:100])
	}
	if f.Sort != "newest" && f.Sort != "oldest" {
		f.Sort = "name"
	}
	f.Page, _ = strconv.Atoi(values.Get("page"))
	if f.Page < 1 {
		f.Page = 1
	}
	return f
}

type listFilter struct {
	Search string
	Page   int
}
type participantFilters struct {
	Roster        rosterFilter
	Groups, Exams listFilter
}
type listPageInfo struct {
	Total, Page, Pages, First, Last int
	URL, Prev, Next, Clear          string
	Links                           []rosterPageLink
}

func parseListFilter(values url.Values, prefix string) listFilter {
	search := strings.TrimSpace(values.Get(prefix + "_q"))
	if len([]rune(search)) > 100 {
		search = string([]rune(search)[:100])
	}
	page, _ := strconv.Atoi(values.Get(prefix + "_page"))
	if page < 1 {
		page = 1
	}
	return listFilter{Search: search, Page: page}
}
func parseParticipantFilters(values url.Values) participantFilters {
	return participantFilters{Roster: parseRosterFilter(values), Groups: parseListFilter(values, "group"), Exams: parseListFilter(values, "exam")}
}
func participantListURL(exam int64, f participantFilters) string {
	v := url.Values{}
	if exam > 0 {
		v.Set("exam", strconv.FormatInt(exam, 10))
	}
	if f.Roster.Sort != "" {
		v.Set("sort", f.Roster.Sort)
	}
	if f.Roster.Search != "" {
		v.Set("q", f.Roster.Search)
	}
	if f.Roster.Page > 1 {
		v.Set("page", strconv.Itoa(f.Roster.Page))
	}
	if f.Groups.Search != "" {
		v.Set("group_q", f.Groups.Search)
	}
	if f.Groups.Page > 1 {
		v.Set("group_page", strconv.Itoa(f.Groups.Page))
	}
	if f.Exams.Search != "" {
		v.Set("exam_q", f.Exams.Search)
	}
	if f.Exams.Page > 1 {
		v.Set("exam_page", strconv.Itoa(f.Exams.Page))
	}
	return "/app/participants/exams?" + v.Encode()
}
func makeListPage(total int, page int, pageURL func(int) string) listPageInfo {
	p := listPageInfo{Total: total, Page: page, Pages: (total + 14) / 15}
	if p.Pages < 1 {
		p.Pages = 1
	}
	if p.Page < 1 {
		p.Page = 1
	}
	if p.Page > p.Pages {
		p.Page = p.Pages
	}
	if total > 0 {
		p.First = (p.Page-1)*15 + 1
		p.Last = p.Page * 15
		if p.Last > total {
			p.Last = total
		}
	}
	p.URL = pageURL(p.Page)
	if p.Page > 1 {
		p.Prev = pageURL(p.Page - 1)
	}
	if p.Page < p.Pages {
		p.Next = pageURL(p.Page + 1)
	}
	start, end := p.Page-2, p.Page+2
	if start < 1 {
		start = 1
	}
	if end > p.Pages {
		end = p.Pages
	}
	for i := start; i <= end; i++ {
		p.Links = append(p.Links, rosterPageLink{Number: i, URL: pageURL(i), Current: i == p.Page})
	}
	return p
}
func escapeListSearch(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(normalizeGroupSearch(value))
}

type participantsPageData struct {
	Exams                                                         []participantExamOption
	SelectedOption                                                *participantExamOption
	ExamFilter, GroupFilter                                       listFilter
	ExamList, GroupList                                           listPageInfo
	HasExams                                                      bool
	SelectedExam                                                  int64
	FormExam                                                      int64
	ActiveTab                                                     string
	Entries                                                       []participantEntry
	Error                                                         string
	Message                                                       string
	Groups                                                        []examGroupOption
	ExamStarted                                                   bool
	RosterDiffers                                                 bool
	ConnectedCount                                                int
	GroupMemberCount                                              int
	RosterSearch, RosterSort                                      string
	RosterTotal, RosterPage, RosterPages, RosterFirst, RosterLast int
	RosterURL, RosterPrev, RosterNext, RosterClear                string
	RosterLinks                                                   []rosterPageLink
	Values                                                        map[string]string
}

func (a *App) participantPageAccess(w http.ResponseWriter, r *http.Request) *auth.User {
	u := a.need(w, r)
	if u == nil || !a.requireRole(w, r, "مدیریت شرکت‌کنندگان", u.CanOperate()) {
		return nil
	}
	limits, err := a.LimitsOf(r.Context(), u.TenantID)
	if err != nil || !limits.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "وضعیت حساب اجازهٔ مدیریت فهرست شرکت‌کنندگان را نمی‌دهد.")
		return nil
	}
	return u
}

type examGroupOption struct {
	ID       int64
	Name     string
	Count    int
	Attached bool
}

// Participants is the sidebar destination for viewing and managing exam rosters.
func (a *App) Participants(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	selected, _ := strconv.ParseInt(r.URL.Query().Get("exam"), 10, 64)
	d := participantsPageData{SelectedExam: selected, FormExam: selected, ActiveTab: "excel", Values: map[string]string{}, Error: r.URL.Query().Get("err"), Message: r.URL.Query().Get("ok")}
	filters := parseParticipantFilters(r.URL.Query())
	d.ExamFilter, d.GroupFilter = filters.Exams, filters.Groups
	err := a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		// Select the current exam independently from the filtered search page.
		if d.SelectedExam == 0 {
			err := tx.QueryRowContext(ctx, `SELECT id FROM exams WHERE tenant_id=$1 AND deleted_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 1`, u.TenantID).Scan(&d.SelectedExam)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if d.SelectedExam > 0 {
			var selected participantExamOption
			err := tx.QueryRowContext(ctx, `SELECT e.id,e.title,e.status,(SELECT count(*) FROM exam_roster p WHERE p.exam_id=e.id AND p.tenant_id=e.tenant_id), e.starts_at<=clock_timestamp(), COALESCE(e.settings->>'access_mode','') FROM exams e WHERE e.id=$1 AND e.tenant_id=$2 AND e.deleted_at IS NULL`, d.SelectedExam, u.TenantID).Scan(&selected.ID, &selected.Title, &selected.Status, &selected.Count, &selected.Started, &selected.AccessMode)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if errors.Is(err, sql.ErrNoRows) {
				d.SelectedExam = 0
			} else {
				d.SelectedOption = &selected
				d.ExamStarted = selected.Started
			}
		}
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM exams WHERE tenant_id=$1 AND deleted_at IS NULL)`, u.TenantID).Scan(&d.HasExams); err != nil {
			return err
		}
		examSearch := escapeListSearch(filters.Exams.Search)
		const examWhere = ` FROM exams e WHERE e.tenant_id=$1 AND e.deleted_at IS NULL AND ($2='' OR lower(translate(e.title,'۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩يك','01234567890123456789یک')) LIKE '%' || $2 || '%' ESCAPE '\')`
		var examTotal int
		if err := tx.QueryRowContext(ctx, `SELECT count(*)`+examWhere, u.TenantID, examSearch).Scan(&examTotal); err != nil {
			return err
		}
		d.ExamList = makeListPage(examTotal, filters.Exams.Page, func(page int) string { f := filters; f.Exams.Page = page; return participantListURL(d.SelectedExam, f) })
		filters.Exams.Page = d.ExamList.Page
		d.ExamFilter = filters.Exams
		examClear := filters
		examClear.Exams = listFilter{Page: 1}
		d.ExamList.Clear = participantListURL(d.SelectedExam, examClear)
		rows, err := tx.QueryContext(ctx, `SELECT e.id,e.title,e.status,(SELECT count(*) FROM exam_roster p WHERE p.exam_id=e.id AND p.tenant_id=e.tenant_id),e.starts_at<=clock_timestamp()`+examWhere+` ORDER BY e.created_at DESC,e.id DESC LIMIT 15 OFFSET $3`, u.TenantID, examSearch, (d.ExamList.Page-1)*15)
		if err != nil {
			return err
		}
		for rows.Next() {
			var e participantExamOption
			if err = rows.Scan(&e.ID, &e.Title, &e.Status, &e.Count, &e.Started); err != nil {
				rows.Close()
				return err
			}
			selection := participantFilters{Exams: filters.Exams, Groups: listFilter{Page: 1}, Roster: rosterFilter{Sort: "name", Page: 1}}
			e.URL = participantListURL(e.ID, selection)
			d.Exams = append(d.Exams, e)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if d.SelectedExam == 0 {
			return nil
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM exam_participant_groups WHERE tenant_id=$1 AND exam_id=$2`, u.TenantID, d.SelectedExam).Scan(&d.ConnectedCount); err != nil {
			return err
		}
		groupSearch := escapeListSearch(filters.Groups.Search)
		const groupWhere = ` FROM participant_groups g WHERE g.tenant_id=$1 AND ($2='' OR lower(translate(g.name,'۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩يك','01234567890123456789یک')) LIKE '%' || $2 || '%' ESCAPE '\')`
		var groupTotal int
		if err := tx.QueryRowContext(ctx, `SELECT count(*)`+groupWhere, u.TenantID, groupSearch).Scan(&groupTotal); err != nil {
			return err
		}
		d.GroupList = makeListPage(groupTotal, filters.Groups.Page, func(page int) string {
			f := filters
			f.Groups.Page = page
			return participantListURL(d.SelectedExam, f)
		})
		filters.Groups.Page = d.GroupList.Page
		d.GroupFilter = filters.Groups
		groupClear := filters
		groupClear.Groups = listFilter{Page: 1}
		d.GroupList.Clear = participantListURL(d.SelectedExam, groupClear)
		groupRows, err := tx.QueryContext(ctx, `SELECT g.id,g.name,(SELECT count(*) FROM participant_group_members m WHERE m.tenant_id=g.tenant_id AND m.group_id=g.id),EXISTS(SELECT 1 FROM exam_participant_groups eg WHERE eg.tenant_id=g.tenant_id AND eg.group_id=g.id AND eg.exam_id=$3)`+groupWhere+` ORDER BY 4 DESC,g.name,g.id LIMIT 15 OFFSET $4`, u.TenantID, groupSearch, d.SelectedExam, (d.GroupList.Page-1)*15)
		if err != nil {
			return err
		}
		for groupRows.Next() {
			var g examGroupOption
			if err = groupRows.Scan(&g.ID, &g.Name, &g.Count, &g.Attached); err != nil {
				groupRows.Close()
				return err
			}
			d.Groups = append(d.Groups, g)
		}
		if err = groupRows.Err(); err != nil {
			groupRows.Close()
			return err
		}
		groupRows.Close()
		// Count distinct profiles, not the sum of group sizes: people can belong
		// to several groups. The roster may also contain independent entries.
		if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT gm.participant_id)
			FROM exam_participant_groups eg JOIN participant_group_members gm
			ON gm.tenant_id=eg.tenant_id AND gm.group_id=eg.group_id
			WHERE eg.tenant_id=$1 AND eg.exam_id=$2`, u.TenantID, d.SelectedExam).Scan(&d.GroupMemberCount); err != nil {
			return err
		}
		if d.ExamStarted {
			// Compare the current roster with the actual desired union, not just
			// a transient flash message. Legacy credentials remain untouched by sync.
			const differenceQuery = `WITH desired AS (
			 SELECT DISTINCT p.id,p.full_name,p.mobile,p.identifier,p.password_hash
			 FROM exam_participant_groups eg JOIN participant_group_members gm
			 ON gm.tenant_id=eg.tenant_id AND gm.group_id=eg.group_id
			 JOIN participant_profiles p ON p.tenant_id=gm.tenant_id AND p.id=gm.participant_id
			 WHERE eg.tenant_id=$1 AND eg.exam_id=$2
			), roster AS (
			 SELECT group_participant_id,full_name,mobile,identifier,password_hash,legacy_credential
			 FROM exam_roster WHERE tenant_id=$1 AND exam_id=$2 AND group_participant_id IS NOT NULL
			)
			SELECT EXISTS(SELECT 1 FROM desired d FULL OUTER JOIN roster r ON r.group_participant_id=d.id
			 WHERE d.id IS NULL OR r.group_participant_id IS NULL OR
			 (NOT r.legacy_credential AND (r.full_name IS DISTINCT FROM d.full_name OR r.mobile IS DISTINCT FROM d.mobile OR
			 r.identifier IS DISTINCT FROM d.identifier OR r.password_hash IS DISTINCT FROM d.password_hash)))`
			if err := tx.QueryRowContext(ctx, differenceQuery, u.TenantID, d.SelectedExam).Scan(&d.RosterDiffers); err != nil {
				return err
			}
		}
		return loadExamRoster(ctx, tx, u.TenantID, &d, filters)
	})
	if err != nil {
		a.Log.Error("Failed to read participant roster", "err", err)
		a.fail(w, r, http.StatusInternalServerError, "خواندن فهرست شرکت‌کنندگان ناموفق بود.")
		return
	}
	d.FormExam = d.SelectedExam
	a.render(w, r, "panel", "participants", "شرکت‌کنندگان آزمون — OmegaForm", "مدیریت فهرست و ورود شرکت‌کنندگان", d)
}

// loadExamRoster limits both the normal view and error fallback to one page.
func loadExamRoster(ctx context.Context, tx *sql.Tx, tenantID int64, d *participantsPageData, filters participantFilters) error {
	filter := filters.Roster
	d.RosterSearch, d.RosterSort, d.RosterPage = filter.Search, filter.Sort, filter.Page
	search := normalizeGroupSearch(filter.Search)
	search = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search)
	where := ` FROM exam_roster r WHERE r.tenant_id=$1 AND r.exam_id=$2 AND ($3='' OR lower(translate(r.full_name || ' ' || r.mobile || ' ' || r.identifier,'۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩يك','01234567890123456789یک')) LIKE '%' || $3 || '%' ESCAPE '\')`
	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+where, tenantID, d.SelectedExam, search).Scan(&d.RosterTotal); err != nil {
		return err
	}
	d.RosterPages = (d.RosterTotal + 14) / 15
	if d.RosterPages < 1 {
		d.RosterPages = 1
	}
	if d.RosterPage > d.RosterPages {
		d.RosterPage = d.RosterPages
	}
	if d.RosterTotal > 0 {
		d.RosterFirst = (d.RosterPage-1)*15 + 1
		d.RosterLast = d.RosterPage * 15
		if d.RosterLast > d.RosterTotal {
			d.RosterLast = d.RosterTotal
		}
	}
	filter.Page = d.RosterPage
	filters.Roster = filter
	d.RosterURL = participantListURL(d.SelectedExam, filters)
	clear := filter
	clear.Search = ""
	clear.Page = 1
	clearFilters := filters
	clearFilters.Roster = clear
	d.RosterClear = participantListURL(d.SelectedExam, clearFilters)
	pageLink := func(page int) string {
		f := filters
		f.Roster.Page = page
		return participantListURL(d.SelectedExam, f)
	}
	if d.RosterPage > 1 {
		d.RosterPrev = pageLink(d.RosterPage - 1)
	}
	if d.RosterPage < d.RosterPages {
		d.RosterNext = pageLink(d.RosterPage + 1)
	}
	start, end := d.RosterPage-2, d.RosterPage+2
	if start < 1 {
		start = 1
	}
	if end > d.RosterPages {
		end = d.RosterPages
	}
	for page := start; page <= end; page++ {
		d.RosterLinks = append(d.RosterLinks, rosterPageLink{Number: page, URL: pageLink(page), Current: page == d.RosterPage})
	}
	order := `r.full_name,r.identifier,r.id`
	if filter.Sort == "newest" {
		order = `r.created_at DESC,r.id DESC`
	}
	if filter.Sort == "oldest" {
		order = `r.created_at,r.id`
	}
	entries, err := tx.QueryContext(ctx, `SELECT r.full_name,r.mobile,r.identifier,r.created_at`+where+` ORDER BY `+order+` LIMIT 15 OFFSET $4`, tenantID, d.SelectedExam, search, (d.RosterPage-1)*15)
	if err != nil {
		return err
	}
	defer entries.Close()
	for entries.Next() {
		var p participantEntry
		var created time.Time
		if err := entries.Scan(&p.Name, &p.Mobile, &p.Username, &created); err != nil {
			return err
		}
		p.Created = fmtLocal(created)
		d.Entries = append(d.Entries, p)
	}
	return entries.Err()
}

// AddParticipant manually adds one participant; any generated password is returned only in this response.
func (a *App) AddParticipant(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "درخواست نامعتبر است", http.StatusBadRequest)
		return
	}
	values := map[string]string{"exam": r.FormValue("exam"), "name": strings.TrimSpace(r.FormValue("name")), "mobile": strings.TrimSpace(r.FormValue("mobile")), "username": strings.TrimSpace(r.FormValue("username"))}
	id, err := strconv.ParseInt(values["exam"], 10, 64)
	if err != nil || id <= 0 {
		a.renderParticipantsError(w, r, u, 0, values, "آزمون را انتخاب کنید.")
		return
	}
	name := values["name"]
	mobile := auth.NormalizeMobile(values["mobile"])
	username := values["username"]
	password := r.FormValue("password")
	if len([]rune(name)) < 2 || len([]rune(name)) > 100 {
		a.renderParticipantsError(w, r, u, id, values, "نام باید بین ۲ تا ۱۰۰ نویسه باشد.")
		return
	}
	if !auth.ValidMobile(mobile) {
		a.renderParticipantsError(w, r, u, id, values, "شماره موبایل معتبر نیست.")
		return
	}
	if len([]rune(username)) < 3 || len([]rune(username)) > 64 {
		a.renderParticipantsError(w, r, u, id, values, "نام کاربری باید بین ۳ تا ۶۴ نویسه باشد.")
		return
	}
	if strings.TrimSpace(password) == "" {
		password, err = randomRosterPassword()
		if err != nil {
			a.renderParticipantsError(w, r, u, id, values, "ساخت رمز تصادفی ناموفق شد.")
			return
		}
	}
	if len([]rune(password)) > 128 {
		a.renderParticipantsError(w, r, u, id, values, "رمز عبور نباید بیشتر از ۱۲۸ نویسه باشد.")
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		a.renderParticipantsError(w, r, u, id, values, "ذخیرهٔ رمز ناموفق بود.")
		return
	}
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var lockedID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, u.TenantID).Scan(&lockedID); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM exam_roster WHERE exam_id=$1 AND tenant_id=$2`, id, u.TenantID).Scan(&count); err != nil {
			return err
		}
		if count >= rosterMaxRows {
			return errParticipantLimit
		}
		var planLimit int
		if err := tx.QueryRowContext(ctx, `SELECT max_participants_per_exam FROM v_tenant_effective_plan WHERE tenant_id=$1`, u.TenantID).Scan(&planLimit); err != nil {
			return err
		}
		if planLimit > 0 && count >= planLimit {
			return errPlanParticipantLimit
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) SELECT $1,e.id,$3,$4,$5,$6 FROM exams e WHERE e.id=$2 AND e.tenant_id=$1 AND e.deleted_at IS NULL`, u.TenantID, id, name, mobile, username, hash)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if inserted == 0 {
			return sql.ErrNoRows
		}
		_, err = tx.ExecContext(ctx, `UPDATE exams SET settings=jsonb_set(COALESCE(settings,'{}'::jsonb),'{access_mode}','"password"'::jsonb,true) WHERE id=$1 AND tenant_id=$2`, id, u.TenantID)
		return err
	})
	if err != nil {
		if err == sql.ErrNoRows {
			a.renderParticipantsError(w, r, u, id, values, "آزمون پیدا نشد.")
			return
		}
		if errors.Is(err, errParticipantLimit) {
			a.renderParticipantsError(w, r, u, id, values, "حداکثر ۵۰۰ شرکت‌کننده برای هر آزمون مجاز است.")
			return
		}
		if errors.Is(err, errPlanParticipantLimit) {
			a.renderParticipantsError(w, r, u, id, values, "ظرفیت پلن این آزمون تکمیل شده است.")
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
			a.renderParticipantsError(w, r, u, id, values, "این نام کاربری یا شماره موبایل قبلاً در فهرست آزمون ثبت شده است.")
			return
		}
		a.Log.Error("Failed to add participant manually", "err", err, "exam", id)
		a.renderParticipantsError(w, r, u, id, values, "ثبت شرکت‌کننده ناموفق بود.")
		return
	}
	var output bytes.Buffer
	writer := csv.NewWriter(&output)
	_ = writer.Write([]string{"name", "mobile", "username", "password"})
	_ = writer.Write([]string{csvSafeCell(name), csvSafeCell(mobile), csvSafeCell(username), csvSafeCell(password)})
	writer.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=participant-%d-credentials.csv", id))
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	_, _ = w.Write(output.Bytes())
}

func (a *App) renderParticipantsError(w http.ResponseWriter, r *http.Request, u *auth.User, examID int64, values map[string]string, message string) {
	d := participantsPageData{SelectedExam: examID, FormExam: examID, ActiveTab: "manual", Error: message, Values: values}
	_ = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var total int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM exams WHERE tenant_id=$1 AND deleted_at IS NULL`, u.TenantID).Scan(&total); err != nil {
			return err
		}
		d.HasExams = total > 0
		if d.SelectedExam == 0 && d.HasExams {
			if err := tx.QueryRowContext(ctx, `SELECT id FROM exams WHERE tenant_id=$1 AND deleted_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 1`, u.TenantID).Scan(&d.SelectedExam); err != nil {
				return err
			}
		}
		if d.SelectedExam > 0 {
			var e participantExamOption
			err := tx.QueryRowContext(ctx, `SELECT e.id,e.title,e.status,(SELECT count(*) FROM exam_roster p WHERE p.exam_id=e.id AND p.tenant_id=e.tenant_id),e.starts_at<=clock_timestamp() FROM exams e WHERE e.tenant_id=$1 AND e.id=$2 AND e.deleted_at IS NULL`, u.TenantID, d.SelectedExam).Scan(&e.ID, &e.Title, &e.Status, &e.Count, &e.Started)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				d.SelectedOption = &e
				d.ExamStarted = e.Started
			} else {
				d.SelectedExam = 0
			}
		}
		filters := participantFilters{Roster: rosterFilter{Sort: "name", Page: 1}, Groups: listFilter{Page: 1}, Exams: listFilter{Page: 1}}
		d.ExamFilter, d.GroupFilter = filters.Exams, filters.Groups
		d.ExamList = makeListPage(total, 1, func(page int) string { f := filters; f.Exams.Page = page; return participantListURL(d.SelectedExam, f) })
		d.ExamList.Clear = participantListURL(d.SelectedExam, filters)
		rows, err := tx.QueryContext(ctx, `SELECT e.id,e.title,e.status,(SELECT count(*) FROM exam_roster p WHERE p.exam_id=e.id AND p.tenant_id=e.tenant_id) FROM exams e WHERE e.tenant_id=$1 AND e.deleted_at IS NULL ORDER BY e.created_at DESC,e.id DESC LIMIT 15`, u.TenantID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var e participantExamOption
			if err := rows.Scan(&e.ID, &e.Title, &e.Status, &e.Count); err != nil {
				rows.Close()
				return err
			}
			e.URL = participantListURL(e.ID, filters)
			d.Exams = append(d.Exams, e)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if d.FormExam == 0 {
			d.FormExam = d.SelectedExam
		}
		return loadExamRoster(ctx, tx, u.TenantID, &d, participantFilters{Roster: rosterFilter{Sort: "name", Page: 1}})
	})
	a.render(w, r, "panel", "participants", "شرکت‌کنندگان آزمون — OmegaForm", "مدیریت فهرست و ورود شرکت‌کنندگان", d)
}
