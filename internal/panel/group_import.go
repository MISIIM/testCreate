package panel

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/xlsxread"
)

// Password never appears in rendered HTML. An empty password input means keep
// the draft value; the separate clear checkbox deliberately removes it.
type groupDraftRow struct {
	Number                                                                   int
	Name, First, Last, Mobile, Login, Password                               string
	Removed                                                                  bool
	Problem, NameError, MobileError, LoginError, PasswordError, AccountError string
	ExistingName, ExistingIdentifier                                         string
	CanReuse, NeedsReview                                                    bool
	PasswordConflictMobile                                                   string
	profileExists, passwordCheckValid, passwordMatches                       bool
	profileHash, checkedHash                                                 sql.NullString
	existingMobile                                                           string
	existingID                                                               int64
	approvedID                                                               int64
	approvedMobile, approvedIdentifier, approvedName                         string
	approvedHash                                                             sql.NullString
	checkedPassword                                                          [32]byte
}

func (r groupDraftRow) PasswordSet() bool { return r.Password != "" }

// Cache only a digest and the verified hash for the lifetime of this draft;
// editing the password or changing the stored hash invalidates the cache.
func (r *groupDraftRow) matchesPassword(hash sql.NullString) bool {
	digest := sha256.Sum256([]byte(r.Password))
	if !r.passwordCheckValid || r.checkedHash != hash || r.checkedPassword != digest {
		r.passwordMatches = hash.Valid && auth.VerifyPassword(hash.String, r.Password)
		r.checkedHash, r.checkedPassword, r.passwordCheckValid = hash, digest, true
	}
	return r.passwordMatches
}

type groupPreviewData struct {
	GroupID                     int64
	GroupName, Token, Error     string
	Headers                     []rosterHeader
	SelectedCol                 int
	Rows                        []groupDraftRow
	Errors                      int
	Reviewed, HasFirst, HasLast bool
	Remaining                   int
	RemainingSeconds            int
}

func groupValue(row rosterInputRow, col int) string {
	if col < 0 || col >= len(row.Values) {
		return ""
	}
	return strings.TrimSpace(row.Values[col])
}
func initGroupRows(d *rosterDraft, col int) {
	if d.GroupRows != nil {
		return
	}
	for i, r := range d.Rows {
		d.GroupRows = append(d.GroupRows, groupDraftRow{Number: r.Number, Name: groupValue(r, d.NameCol), First: groupValue(r, d.FirstCol), Last: groupValue(r, d.LastCol), Mobile: groupValue(r, d.MobileCol), Login: groupValue(r, col), Password: groupValue(r, d.PasswordCol)})
		if d.PasswordCol >= 0 && d.PasswordCol < len(d.Rows[i].Values) {
			d.Rows[i].Values[d.PasswordCol] = ""
		}
	}
}
func (a *App) showGroupPreview(w http.ResponseWriter, r *http.Request, d *rosterDraft, message string) {
	data := groupPreviewData{GroupID: d.ExamID, Token: d.Token, SelectedCol: d.SelectedCol, Rows: d.GroupRows, Errors: d.Errors, Reviewed: d.Reviewed, HasFirst: d.HasFirst, HasLast: d.HasLast, Error: message, RemainingSeconds: max(0, int(time.Until(d.Expires).Seconds()))}
	for _, row := range d.GroupRows {
		if !row.Removed {
			data.Remaining++
		}
	}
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

// Missing name or mobile headers become blank, editable draft fields rather
// than forcing an organizer to edit and re-upload the workbook.
func prepareGroupHeaders(rows [][]string) ([]string, [][]string) {
	if len(rows) == 0 {
		return nil, rows
	}
	name, last, mobile, width := false, false, false, 0
	for _, row := range rows {
		if len(row) > width {
			width = len(row)
		}
	}
	for _, h := range rows[0] {
		switch normalizeHeader(h) {
		case "name", "first_name":
			name = true
		case "last_name":
			last = true
		case "mobile":
			mobile = true
		}
	}
	if name && mobile {
		return nil, rows
	}
	for len(rows[0]) < width {
		rows[0] = append(rows[0], "")
	}
	var missing []string
	add := func(header, label string) {
		col := len(rows[0])
		rows[0] = append(rows[0], header)
		for i := 1; i < len(rows); i++ {
			for len(rows[i]) <= col {
				rows[i] = append(rows[i], "")
			}
		}
		missing = append(missing, label)
	}
	if !name {
		if last {
			add("first_name", "نام")
		} else {
			add("name", "نام")
		}
	}
	if !mobile {
		add("mobile", "موبایل")
	}
	return missing, rows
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
	missing, rows := prepareGroupHeaders(rows)
	d, err := makeRosterDraft(rows, u.TenantID, u.ID, gid)
	if err != nil {
		a.groupRedirect(w, r, gid, groupError(err.Error()))
		return
	}
	if !saveRosterDraft(d) {
		http.Error(w, "ظرفیت پیش‌نمایش پر است؛ دوباره تلاش کنید", 503)
		return
	}
	col := defaultRosterLoginColumn(d)
	d.SelectedCol = col
	initGroupRows(d, col)
	msg := ""
	if len(missing) > 0 {
		msg = "ستون «" + strings.Join(missing, " و ") + "» در فایل پیدا نشد؛ مقادیر آن را در پیش‌نمایش وارد کنید."
	}
	if col < 0 {
		msg = joinProblem(msg, "ستون نام کاربری را انتخاب کنید")
	} else if err := a.validateGroupRows(r.Context(), u, d, ""); err != nil {
		msg = joinProblem(msg, groupPublicError(err))
	}
	a.showGroupPreview(w, r, d, msg)
}

// applyGroupForm updates the in-memory draft only; no database writes occur.
// Password fields are write-only to avoid exposing XLSX secrets in HTML.
func applyGroupForm(r *http.Request, d *rosterDraft, col int) error {
	if !rosterLoginColumn(d, col) {
		return groupError("ستون نام کاربری نامعتبر است")
	}
	if err := r.ParseForm(); err != nil {
		return groupError("درخواست نامعتبر است")
	}
	initGroupRows(d, col)
	changedColumn := d.SelectedCol != col
	d.SelectedCol = col
	for i := range d.GroupRows {
		row := &d.GroupRows[i]
		prefix := fmt.Sprintf("row.%d.", row.Number)
		update := func(key string, dst *string) {
			if values, ok := r.PostForm[prefix+key]; ok && len(values) > 0 {
				*dst = strings.TrimSpace(values[0])
			}
		}
		update("name", &row.Name)
		update("first", &row.First)
		update("last", &row.Last)
		update("mobile", &row.Mobile)
		update("login", &row.Login)
		if pw := r.PostForm.Get(prefix + "password"); pw != "" {
			row.Password = strings.TrimSpace(pw)
		}
		if r.PostForm.Get(prefix+"clear_password") == "on" {
			row.Password = ""
		}
		if changedColumn {
			row.Login = groupValue(d.Rows[i], col)
		}
	}
	return nil
}

type existingGroupProfile struct {
	id               int64
	name, identifier string
	hash             sql.NullString
	review           bool
}
type previewExamRoster struct {
	title         string
	legacyMobiles map[string]bool
	participants  map[string]sql.NullInt64
	identifiers   map[string][]string
}

func (a *App) validateGroupRows(ctx context.Context, u *auth.User, d *rosterDraft, action string) error {
	existing := map[string]existingGroupProfile{}
	exams := map[int64]*previewExamRoster{}
	mobiles := make([]string, 0, len(d.GroupRows))
	for _, row := range d.GroupRows {
		mobiles = append(mobiles, auth.NormalizeMobile(row.Mobile))
	}
	err := a.DB.InScope(ctx, db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		if err := validGroup(ctx, tx, u.TenantID, d.ExamID); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,mobile,full_name,COALESCE(identifier,''),password_hash,needs_review FROM participant_profiles WHERE tenant_id=$1 AND mobile=ANY($2)`, u.TenantID, pq.Array(mobiles))
		if err != nil {
			return err
		}
		for rows.Next() {
			var mobile string
			var p existingGroupProfile
			if err := rows.Scan(&p.id, &mobile, &p.name, &p.identifier, &p.hash, &p.review); err != nil {
				rows.Close()
				return err
			}
			existing[mobile] = p
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		rows, err = tx.QueryContext(ctx, `SELECT e.id,e.title,r.mobile,r.identifier,r.legacy_credential,r.group_participant_id FROM exam_participant_groups eg JOIN exams e ON e.id=eg.exam_id AND e.tenant_id=eg.tenant_id JOIN exam_roster r ON r.exam_id=e.id AND r.tenant_id=e.tenant_id WHERE eg.tenant_id=$1 AND eg.group_id=$2 AND e.deleted_at IS NULL AND e.starts_at>clock_timestamp() ORDER BY e.id`, u.TenantID, d.ExamID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var title, mobile, ident string
			var legacy bool
			var participant sql.NullInt64
			if err := rows.Scan(&id, &title, &mobile, &ident, &legacy, &participant); err != nil {
				return err
			}
			exam := exams[id]
			if exam == nil {
				exam = &previewExamRoster{title: title, legacyMobiles: map[string]bool{}, participants: map[string]sql.NullInt64{}, identifiers: map[string][]string{}}
				exams[id] = exam
			}
			exam.participants[mobile] = participant
			if legacy {
				exam.legacyMobiles[mobile] = true
			}
			norm := auth.NormalizeExamIdentifier(ident)
			exam.identifiers[norm] = append(exam.identifiers[norm], mobile)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	parts := strings.SplitN(action, ":", 2)
	if len(parts) == 2 {
		n, e := strconv.Atoi(parts[1])
		if e != nil {
			return groupError("عملیات ردیف نامعتبر است")
		}
		found := false
		for i := range d.GroupRows {
			row := &d.GroupRows[i]
			if row.Number != n {
				continue
			}
			found = true
			switch parts[0] {
			case "remove":
				row.Removed = true
			case "restore":
				row.Removed = false
			case "reuse":
				mobile := auth.NormalizeMobile(row.Mobile)
				p, ok := existing[mobile]
				// Consent is only for the account that was shown on the previous
				// preview, not a newly edited mobile or a concurrently changed account.
				if row.Removed || !row.CanReuse || !ok || p.identifier == "" || p.review || mobile != row.existingMobile || p.id != row.existingID || p.identifier != row.ExistingIdentifier || p.name != row.ExistingName || p.hash != row.profileHash {
					row.CanReuse = false
					d.Reviewed = false
					return groupError("اطلاعات حساب یا موبایل تغییر کرده است؛ ابتدا دوباره بررسی کنید")
				}
				row.Login = p.identifier
				row.Password = ""
				row.PasswordConflictMobile = ""
				row.approvedID, row.approvedMobile, row.approvedIdentifier, row.approvedName, row.approvedHash = p.id, mobile, p.identifier, p.name, p.hash
			default:
				return groupError("عملیات نامعتبر است")
			}
		}
		if !found {
			return groupError("ردیف پیدا نشد")
		}
	} else if action != "" && action != "review" {
		return groupError("عملیات نامعتبر است")
	}
	d.Errors = 0
	seenLogin, seenMobile := map[string]int{}, map[string]int{}
	for i := range d.GroupRows {
		row := &d.GroupRows[i]
		row.Problem = ""
		row.NameError, row.MobileError, row.LoginError, row.PasswordError, row.AccountError = "", "", "", "", ""
		mark := func(field *string, message string) {
			*field = joinProblem(*field, message)
			row.Problem = joinProblem(row.Problem, message)
		}
		row.ExistingName = ""
		row.ExistingIdentifier = ""
		row.CanReuse = false
		row.NeedsReview = false
		row.profileExists, row.profileHash = false, sql.NullString{}
		row.existingMobile, row.existingID = "", 0
		if row.Removed {
			continue
		}
		name := strings.TrimSpace(row.Name)
		if d.HasFirst {
			name = strings.TrimSpace(row.First + " " + row.Last)
		}
		if len([]rune(name)) < 2 || len([]rune(name)) > 100 || (d.HasFirst && d.HasLast && (row.First == "" || row.Last == "")) {
			mark(&row.NameError, "نام یا نام خانوادگی نامعتبر است")
		}
		mobile := auth.NormalizeMobile(row.Mobile)
		if !auth.ValidMobile(mobile) {
			mark(&row.MobileError, "شماره موبایل نامعتبر است")
		}
		if len([]rune(row.Login)) < 3 || len([]rune(row.Login)) > 64 {
			mark(&row.LoginError, "نام کاربری باید ۳ تا ۶۴ نویسه باشد")
		}
		if len([]rune(row.Password)) > 128 {
			mark(&row.PasswordError, "رمز عبور نباید بیش از ۱۲۸ نویسه باشد")
		}
		norm := auth.NormalizeExamIdentifier(row.Login)
		if first, ok := seenLogin[norm]; norm != "" && ok {
			mark(&row.LoginError, fmt.Sprintf("نام کاربری با ردیف %d تکراری است", first))
		} else if norm != "" {
			seenLogin[norm] = row.Number
		}
		if first, ok := seenMobile[mobile]; mobile != "" && ok {
			mark(&row.MobileError, fmt.Sprintf("موبایل با ردیف %d تکراری است", first))
		} else if mobile != "" {
			seenMobile[mobile] = row.Number
		}
		if row.PasswordConflictMobile != mobile {
			row.PasswordConflictMobile = ""
		}
		if row.approvedMobile != "" && row.approvedMobile != mobile {
			row.approvedID, row.approvedMobile, row.approvedIdentifier, row.approvedName, row.approvedHash = 0, "", "", "", sql.NullString{}
		}
		if p, ok := existing[mobile]; ok {
			row.profileExists, row.profileHash = true, p.hash
			row.existingMobile, row.existingID = mobile, p.id
			row.ExistingName = p.name
			row.ExistingIdentifier = p.identifier
			row.NeedsReview = p.review
			conflict := p.identifier != "" && row.Login != p.identifier
			if row.approvedID != 0 && (p.id != row.approvedID || p.identifier != row.approvedIdentifier || p.name != row.approvedName || p.hash != row.approvedHash) {
				conflict = true
			}
			if row.Password != "" {
				if p.review || !row.matchesPassword(p.hash) {
					conflict = true
					row.PasswordConflictMobile = mobile
				} else {
					row.PasswordConflictMobile = ""
				}
			} else if row.PasswordConflictMobile == mobile && mobile != "" {
				conflict = true
			}
			if p.review || p.identifier == "" {
				mark(&row.AccountError, "اطلاعات ورود این فرد نیازمند بررسی در گروه قبلی است")
			} else if conflict {
				mark(&row.AccountError, "اطلاعات این موبایل با حساب موجود متفاوت است")
				row.CanReuse = true
			}
		} else if row.approvedID != 0 {
			mark(&row.AccountError, "حساب تأییدشده دیگر وجود ندارد؛ موبایل را بررسی کنید")
		}
		for _, exam := range exams {
			if participant, found := exam.participants[mobile]; found {
				profile, known := existing[mobile]
				if !known || !participant.Valid || participant.Int64 != profile.id {
					mark(&row.MobileError, fmt.Sprintf("این موبایل در فهرست آزمون «%s» با هویت دیگری ثبت شده است", exam.title))
					continue
				}
			}
			// An old roster entry deliberately keeps its own login.
			if exam.legacyMobiles[mobile] {
				continue
			}
			for _, otherMobile := range exam.identifiers[norm] {
				if norm != "" && otherMobile != mobile {
					mark(&row.LoginError, fmt.Sprintf("این نام کاربری در آزمون «%s» به فرد دیگری تعلق دارد", exam.title))
					break
				}
			}
		}
		if row.Problem != "" {
			d.Errors++
		}
	}
	return nil
}
func (a *App) ReviewGroupImport(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "درخواست نامعتبر یا بیش از حد بزرگ است", http.StatusBadRequest)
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
	if err = applyGroupForm(r, d, col); err != nil {
		a.showGroupPreview(w, r, d, groupPublicError(err))
		return
	}
	if err = a.validateGroupRows(r.Context(), u, d, r.FormValue("action")); err != nil {
		a.showGroupPreview(w, r, d, groupPublicError(err))
		return
	}
	d.Reviewed = true
	a.showGroupPreview(w, r, d, "")
}
func (a *App) CommitGroupImport(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "درخواست نامعتبر یا بیش از حد بزرگ است", http.StatusBadRequest)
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
	needReview := !d.Reviewed || d.SelectedCol != col
	if err = applyGroupForm(r, d, col); err != nil {
		a.showGroupPreview(w, r, d, groupPublicError(err))
		return
	}
	if err = a.validateGroupRows(r.Context(), u, d, ""); err != nil {
		a.showGroupPreview(w, r, d, groupPublicError(err))
		return
	}
	if needReview {
		d.Reviewed = true
		a.showGroupPreview(w, r, d, "ابتدا ستون و اصلاحات را بررسی و تأیید کنید")
		return
	}
	if d.Errors > 0 {
		a.showGroupPreview(w, r, d, "خطاهای ردیف‌ها را اصلاح کنید")
		return
	}
	type item struct {
		name, mobile, ident, pw, hash string
		knownExisting                 bool
		profileHash                   sql.NullString
	}
	items := make([]item, 0, len(d.GroupRows))
	for _, row := range d.GroupRows {
		if row.Removed {
			continue
		}
		name := row.Name
		if d.HasFirst {
			name = strings.TrimSpace(row.First + " " + row.Last)
		}
		p := item{name: name, mobile: auth.NormalizeMobile(row.Mobile), ident: row.Login, pw: row.Password, knownExisting: row.profileExists, profileHash: row.profileHash}
		if !p.knownExisting && p.pw == "" {
			p.pw, err = randomRosterPassword()
			if err != nil {
				a.showGroupPreview(w, r, d, "ساخت رمز ناموفق بود")
				return
			}
		}
		if !p.knownExisting {
			p.hash, err = auth.HashPassword(p.pw)
			if err != nil {
				a.showGroupPreview(w, r, d, "درهم‌سازی رمز ناموفق بود")
				return
			}
		}
		items = append(items, p)
	}
	if len(items) == 0 {
		a.showGroupPreview(w, r, d, "دست‌کم یک ردیف را برای ثبت نگه دارید")
		return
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
			// If identity or password changed after preview, retry instead of
			// implicitly accepting a different account or a stale password.
			if (e == nil) != p.knownExisting || (e == nil && (oldHash != p.profileHash || review)) {
				return groupError("اطلاعات حساب موجود تغییر کرده است؛ ردیف را دوباره بررسی کنید")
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
