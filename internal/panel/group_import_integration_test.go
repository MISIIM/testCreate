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
	attach := url.Values{"group": {group}, "exam": {strconv.FormatInt(exam, 10)}, "action": {"attach"}}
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
	if w.Code != 200 || !strings.Contains(w.Body.String(), "همخوان نیست") || countMembers() != 2 {
		t.Fatalf("conflicting import was partially committed: %d", w.Code)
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
}
