package panel

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func groupWorkbook(t *testing.T) []byte {
	t.Helper()
	files := map[string]string{
		"xl/workbook.xml":            `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="worksheets/sheet1.xml" Type="worksheet"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>name</t></is></c><c r="B1" t="inlineStr"><is><t>mobile</t></is></c><c r="C1" t="inlineStr"><is><t>username</t></is></c><c r="D1" t="inlineStr"><is><t>password</t></is></c></row><row r="2"><c r="A2" t="inlineStr"><is><t>Test Person</t></is></c><c r="B2" t="inlineStr"><is><t>09120001234</t></is></c><c r="C2" t="inlineStr"><is><t>test-person</t></is></c><c r="D2" t="inlineStr"><is><t>password123</t></is></c></row></sheetData></worksheet>`,
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, e := z.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.WriteString(w, s); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func workbookWithMissingMobile(t *testing.T) []byte {
	t.Helper()
	original := groupWorkbook(t)
	z, err := zip.NewReader(bytes.NewReader(original), int64(len(original)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		body, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		if f.Name == "xl/worksheets/sheet1.xml" {
			s := string(body)
			s = strings.Replace(s, "<t>mobile</t>", "<t>unknown_phone</t>", 1)
			s = strings.Replace(s, "Test Person", "Incomplete Person", 1)
			s = strings.Replace(s, "test-person", "incomplete-user", 1)
			s = strings.Replace(s, "password123", "incomplete-secret", 1)
			body = []byte(s)
		}
		dst, e := w.Create(f.Name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = dst.Write(body); e != nil {
			t.Fatal(e)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestGroupImportRequiresReviewAndConfirmation(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 2, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	var ready bool
	if err = d.SQL().QueryRowContext(ctx, `SELECT to_regclass('participant_profiles') IS NOT NULL`).Scan(&ready); err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Fatal("group migration must be applied")
	}
	var tenant, gid int64
	var xid int64
	if err = d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	if err = d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES ('import test',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("import-test-%d", xid)).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	if err = d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES ($1,'group') RETURNING id`, tenant).Scan(&gid); err != nil {
		t.Fatal(err)
	}
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	u := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	group := strconv.FormatInt(gid, 10)
	request := func(h http.HandlerFunc, body io.Reader, content string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/app/participants/groups/import", body)
		r.Header.Set("Content-Type", content)
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	var exam int64
	if err = d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'future exam',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam); err != nil {
		t.Fatal(err)
	}
	attach := url.Values{"group": {group}, "exam": {strconv.FormatInt(exam, 10)}, "action": {"attach"}, "confirm_access": {"on"}}
	w := request(app.GroupExam, strings.NewReader(attach.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("attach empty group: %d", w.Code)
	}
	var mode string
	if err = d.SQL().QueryRow(`SELECT COALESCE(settings->>'access_mode','') FROM exams WHERE id=$1`, exam).Scan(&mode); err != nil || mode != "password" {
		t.Fatalf("empty attached group left exam open: %q %v", mode, err)
	}
	var form bytes.Buffer
	m := multipart.NewWriter(&form)
	_ = m.WriteField("group", group)
	f, err := m.CreateFormFile("file", "test.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(groupWorkbook(t))
	_ = m.Close()
	w = request(app.PreviewGroupImport, &form, m.FormDataContentType())
	if w.Code != 200 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	token := regexp.MustCompile(`name="draft" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
	if len(token) != 2 {
		t.Fatalf("preview token missing: %s", w.Body.String())
	}
	var count int
	countMembers := func() int {
		if err := d.SQL().QueryRow(`SELECT count(*) FROM participant_group_members WHERE group_id=$1`, gid).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if countMembers() != 0 {
		t.Fatal("preview wrote members")
	}
	values := url.Values{"group": {group}, "draft": {token[1]}, "login_column": {"2"}}
	u.ID = 2
	w = request(app.ReviewGroupImport, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusGone || countMembers() != 0 {
		t.Fatal("another user accessed the preview")
	}
	u.ID = 1
	w = request(app.CommitGroupImport, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded")
	if countMembers() != 0 || !strings.Contains(w.Body.String(), "ابتدا ستون") {
		t.Fatalf("unreviewed commit succeeded: %d", w.Code)
	}
	w = request(app.ReviewGroupImport, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "تأیید و افزودن") {
		t.Fatalf("review: %d %s", w.Code, w.Body.String())
	}
	if countMembers() != 0 {
		t.Fatal("review wrote members")
	}
	w = request(app.CommitGroupImport, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "text/csv") || !strings.Contains(w.Body.String(), "password123") || countMembers() != 1 {
		t.Fatalf("commit: %d %q %q members=%d", w.Code, w.Header().Get("Content-Type"), w.Body.String(), countMembers())
	}
	var hash, username string
	if err = d.SQL().QueryRow(`SELECT identifier,password_hash FROM exam_roster WHERE exam_id=$1`, exam).Scan(&username, &hash); err != nil || username != "test-person" || !auth.VerifyPassword(hash, "password123") {
		t.Fatalf("import was not synchronized with shared login: %s %v", username, err)
	}
	w = request(app.CommitGroupImport, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusGone || countMembers() != 1 {
		t.Fatal("draft replay should fail")
	}
	manual := url.Values{"group": {group}, "name": {"Second Person"}, "mobile": {"09120005678"}, "username": {"second-user"}}
	w = request(app.AddGroupPerson, strings.NewReader(manual.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 {
		t.Fatalf("manual add: %d %s", w.Code, w.Body.String())
	}
	records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	if err != nil || len(records) != 2 || len(records[1]) != 4 {
		t.Fatalf("credential CSV: %v %q", err, w.Body.String())
	}
	if err = d.SQL().QueryRow(`SELECT identifier,password_hash FROM exam_roster WHERE exam_id=$1 AND mobile='09120005678'`, exam).Scan(&username, &hash); err != nil || username != "second-user" || !auth.VerifyPassword(hash, records[1][3]) {
		t.Fatalf("generated credential was not synchronized: %v", err)
	}
	// A conflict late in a confirmed import must not leave an earlier row behind.
	draft, err := makeRosterDraft([][]string{{"name", "mobile", "username", "password"}, {"Third Person", "09120007890", "third-user", "password123"}, {"Test Person", "09120001234", "test-person", "incorrect-password"}}, tenant, u.ID, gid)
	if err != nil {
		t.Fatal(err)
	}
	reviewRosterDraft(draft, 2)
	draft.Reviewed = true
	if !saveRosterDraft(draft) {
		t.Fatal("could not stage conflict test")
	}
	conflict := url.Values{"group": {group}, "draft": {draft.Token}, "login_column": {"2"}}
	w = request(app.CommitGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "حساب موجود متفاوت است") || countMembers() != 2 {
		t.Fatalf("conflicting import was partially committed: %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "تأیید استفاده از حساب موجود") || strings.Contains(w.Body.String(), "incorrect-password") {
		t.Fatal("conflict must offer safe explicit reuse without exposing password")
	}
	var existingHash string
	if err = d.SQL().QueryRow(`SELECT password_hash FROM participant_profiles WHERE tenant_id=$1 AND mobile='09120001234'`, tenant).Scan(&existingHash); err != nil {
		t.Fatal(err)
	}
	// Clearing a mismatched password is not implicit permission to use the
	// existing account; the manager must explicitly choose reuse.
	conflict.Set("row.3.clear_password", "on")
	conflict.Set("action", "review")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "تأیید استفاده از حساب موجود") {
		t.Fatal("clearing a conflicting password silently reused account")
	}
	conflict.Del("row.3.clear_password")
	// The reuse button may only approve the account shown on the previous
	// preview, not a different account typed into the mobile field.
	conflict.Set("row.3.mobile", "09120005678")
	conflict.Set("action", "reuse:3")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "ابتدا دوباره بررسی کنید") || countMembers() != 2 || draft.GroupRows[1].Login != "test-person" {
		t.Fatal("reuse accepted a different mobile than the displayed account")
	}
	conflict.Set("row.3.mobile", "09120001234")
	conflict.Set("action", "review")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "تأیید استفاده از حساب موجود") {
		t.Fatal("original account not offered after rechecking")
	}
	// A credential change since the displayed preview also invalidates consent.
	if _, err = d.SQL().Exec(`UPDATE participant_profiles SET password_hash='changed-hash' WHERE tenant_id=$1 AND mobile='09120001234'`, tenant); err != nil {
		t.Fatal(err)
	}
	conflict.Set("action", "reuse:3")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "ابتدا دوباره بررسی کنید") {
		t.Fatal("reuse accepted a stale account")
	}
	if _, err = d.SQL().Exec(`UPDATE participant_profiles SET password_hash=$2 WHERE tenant_id=$1 AND mobile='09120001234'`, tenant, existingHash); err != nil {
		t.Fatal(err)
	}
	conflict.Set("action", "review")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "تأیید استفاده از حساب موجود") {
		t.Fatal("account was not offered after rechecking")
	}
	conflict.Set("action", "remove:2")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "کنار گذاشته شده") {
		t.Fatalf("explicitly remove row: %d", w.Code)
	}
	conflict.Set("action", "reuse:3")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "تأیید و افزودن") {
		t.Fatalf("reuse review: %d %s", w.Code, w.Body.String())
	}
	// Consent is not transferable to a modified account between review and commit.
	if _, err = d.SQL().Exec(`UPDATE participant_profiles SET password_hash='changed-after-approval' WHERE tenant_id=$1 AND mobile='09120001234'`, tenant); err != nil {
		t.Fatal(err)
	}
	conflict.Del("action")
	w = request(app.CommitGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "تأیید استفاده از حساب موجود") || countMembers() != 2 {
		t.Fatal("commit accepted changed account after approval")
	}
	if _, err = d.SQL().Exec(`UPDATE participant_profiles SET password_hash=$2 WHERE tenant_id=$1 AND mobile='09120001234'`, tenant, existingHash); err != nil {
		t.Fatal(err)
	}
	conflict.Set("action", "review")
	w = request(app.ReviewGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 {
		t.Fatal("rechecking restored account failed")
	}
	conflict.Del("action")
	w = request(app.CommitGroupImport, strings.NewReader(conflict.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusSeeOther || countMembers() != 2 {
		t.Fatalf("reuse commit: %d", w.Code)
	}
	var afterHash string
	if err = d.SQL().QueryRow(`SELECT password_hash FROM participant_profiles WHERE tenant_id=$1 AND mobile='09120001234'`, tenant).Scan(&afterHash); err != nil || afterHash != existingHash {
		t.Fatal("existing credentials changed on reuse")
	}
	var third int
	if err = d.SQL().QueryRow(`SELECT count(*) FROM participant_profiles WHERE tenant_id=$1 AND mobile='09120007890'`, tenant).Scan(&third); err != nil || third != 0 {
		t.Fatalf("partial profile remained: %d %v", third, err)
	}
	u.WorkspaceRole = "viewer"
	w = request(app.AddGroupPerson, strings.NewReader(manual.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusForbidden || countMembers() != 2 {
		t.Fatalf("viewer modified group: %d", w.Code)
	}
	u.WorkspaceRole = "owner"
	var other int64
	if err = d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("import-other-%d", xid)).Scan(&other); err != nil {
		t.Fatal(err)
	}
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	u.TenantID = other
	w = request(app.AddGroupPerson, strings.NewReader(manual.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusSeeOther || countMembers() != 2 {
		t.Fatalf("cross-tenant group modification: %d", w.Code)
	}
	u.TenantID = tenant
	if _, err = d.SQL().Exec(`UPDATE participant_profiles SET needs_review=true WHERE tenant_id=$1 AND mobile='09120001234'`, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SQL().Exec(`UPDATE exam_roster SET legacy_credential=true WHERE tenant_id=$1 AND exam_id=$2 AND mobile='09120001234'`, tenant, exam); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/app/participants?group="+group, nil)
	r = r.WithContext(auth.WithUser(r.Context(), u))
	w = httptest.NewRecorder()
	app.Groups(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "نیازمند بررسی") || !strings.Contains(w.Body.String(), "future exam") || !strings.Contains(w.Body.String(), "test-person") || strings.Contains(w.Body.String(), "password123") {
		t.Fatalf("legacy review page did not show safe details: %d", w.Code)
	}
	// Edit both invalid and valid rows without re-uploading. Explicitly skip
	// the other row and prove only the corrected row is finally inserted.
	editDraft, err := makeRosterDraft([][]string{{"name", "mobile", "username", "password"}, {"A", "bad-number", "duplicate", "hidden-original"}, {"Other Person", "09120009998", "duplicate", "other-secret"}}, tenant, u.ID, gid)
	if err != nil {
		t.Fatal(err)
	}
	if !saveRosterDraft(editDraft) {
		t.Fatal("could not create editable draft")
	}
	edit := url.Values{"group": {group}, "draft": {editDraft.Token}, "login_column": {"2"}, "action": {"review"}}
	w = request(app.ReviewGroupImport, strings.NewReader(edit.Encode()), "application/x-www-form-urlencoded")
	for _, want := range []string{"نام یا نام خانوادگی نامعتبر", "شماره موبایل نامعتبر", "نام کاربری با ردیف", `name="row.2.name"`, `name="row.3.login"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("editable preview missing %q", want)
		}
	}
	if strings.Contains(w.Body.String(), "hidden-original") || strings.Contains(w.Body.String(), "other-secret") || countMembers() != 2 {
		t.Fatal("preview exposed passwords or modified data")
	}
	edit.Set("row.2.name", "Corrected Person")
	edit.Set("row.2.mobile", "09120007890")
	edit.Set("row.2.login", "corrected-user")
	edit.Set("row.2.password", "new-secret-123")
	edit.Set("row.3.login", "changed-valid-user")
	edit.Set("action", "remove:3")
	w = request(app.ReviewGroupImport, strings.NewReader(edit.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "کنار گذاشته شده") || !strings.Contains(w.Body.String(), "تأیید و افزودن") || strings.Contains(w.Body.String(), "new-secret-123") || countMembers() != 2 {
		t.Fatalf("corrected preview unexpected: %d", w.Code)
	}
	edit.Del("row.2.password")
	edit.Set("action", "restore:3")
	w = request(app.ReviewGroupImport, strings.NewReader(edit.Encode()), "application/x-www-form-urlencoded")
	if strings.Contains(w.Body.String(), "کنار گذاشته شده") || !strings.Contains(w.Body.String(), "changed-valid-user") {
		t.Fatal("restore lost the previously edited row")
	}
	edit.Set("action", "remove:3")
	w = request(app.ReviewGroupImport, strings.NewReader(edit.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "کنار گذاشته شده") {
		t.Fatal("row was not removed again")
	}
	edit.Del("action")
	edit.Del("row.2.password") // blank input keeps the edited draft password
	w = request(app.CommitGroupImport, strings.NewReader(edit.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "new-secret-123") || countMembers() != 3 {
		t.Fatalf("corrected commit: %d %s", w.Code, w.Body.String())
	}
	var editedHash string
	if err = d.SQL().QueryRow(`SELECT password_hash FROM exam_roster WHERE exam_id=$1 AND mobile='09120007890'`, exam).Scan(&editedHash); err != nil || !auth.VerifyPassword(editedHash, "new-secret-123") {
		t.Fatal("corrected credentials were not saved")
	}
	var skipped int
	if err = d.SQL().QueryRow(`SELECT count(*) FROM participant_profiles WHERE tenant_id=$1 AND mobile='09120009998'`, tenant).Scan(&skipped); err != nil || skipped != 0 {
		t.Fatal("explicitly skipped row was inserted")
	}
	// A normalized username collision with an attached exam is shown beside
	// the editable field, before the transaction attempts any insert.
	collision, err := makeRosterDraft([][]string{{"name", "mobile", "username"}, {"New Person", "09120004444", "testperson"}}, tenant, u.ID, gid)
	if err != nil {
		t.Fatal(err)
	}
	if !saveRosterDraft(collision) {
		t.Fatal("could not stage collision")
	}
	values2 := url.Values{"group": {group}, "draft": {collision.Token}, "login_column": {"2"}, "action": {"review"}}
	w = request(app.ReviewGroupImport, strings.NewReader(values2.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "در آزمون «future exam»") || strings.Contains(w.Body.String(), `formaction="/app/participants/groups/import/commit"`) || countMembers() != 3 {
		t.Fatal("exam username collision not caught during preview")
	}
	values2.Set("row.2.login", "free-new-user")
	w = request(app.ReviewGroupImport, strings.NewReader(values2.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "تأیید و افزودن") || countMembers() != 3 {
		t.Fatal("corrected exam conflict was not reviewable")
	}
	// Even a missing mobile column can be filled in the preview, without
	// requiring a workbook edit or a second upload.
	var upload bytes.Buffer
	multipartForm := multipart.NewWriter(&upload)
	_ = multipartForm.WriteField("group", group)
	file, err := multipartForm.CreateFormFile("file", "missing-mobile.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write(workbookWithMissingMobile(t))
	_ = multipartForm.Close()
	w = request(app.PreviewGroupImport, &upload, multipartForm.FormDataContentType())
	if w.Code != 200 || !strings.Contains(w.Body.String(), "ستون «موبایل»") || !strings.Contains(w.Body.String(), "شماره موبایل نامعتبر") || strings.Contains(w.Body.String(), "incomplete-secret") {
		t.Fatalf("missing-column preview: %d %s", w.Code, w.Body.String())
	}
	token2 := regexp.MustCompile(`name="draft" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
	if len(token2) != 2 {
		t.Fatal("missing draft token")
	}
	v := url.Values{"group": {group}, "draft": {token2[1]}, "login_column": {"2"}, "row.2.mobile": {"09120003333"}, "action": {"review"}}
	w = request(app.ReviewGroupImport, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "تأیید و افزودن") || countMembers() != 3 {
		t.Fatal("missing mobile could not be fixed in preview")
	}
	v.Del("action")
	w = request(app.CommitGroupImport, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "incomplete-secret") || countMembers() != 4 {
		t.Fatalf("missing-column corrected commit: %d", w.Code)
	}
}
