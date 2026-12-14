package panel

import (
	"bytes"
	"database/sql"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/web"
)

func TestGroupFormSeparateNamesAndColumnChange(t *testing.T) {
	d, err := makeRosterDraft([][]string{{"first_name", "last_name", "mobile", "username", "student_code", "password"}, {"Old", "Name", "09120000000", "old-user", "student-1", "secret-password"}}, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	d.SelectedCol = 3
	initGroupRows(d, 3)
	if d.Rows[0].Values[d.PasswordCol] != "" {
		t.Fatal("password remained duplicated in raw draft")
	}
	v := url.Values{"row.2.first": {"New"}, "row.2.last": {"Person"}, "row.2.mobile": {"09121111111"}, "row.2.login": {"edited-user"}, "row.2.password": {"new-secret"}}
	r := httptest.NewRequest("POST", "/", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := applyGroupForm(r, d, 4); err != nil {
		t.Fatal(err)
	}
	p := d.GroupRows[0]
	if p.First != "New" || p.Last != "Person" || p.Mobile != "09121111111" || p.Login != "student-1" || p.Password != "new-secret" {
		t.Fatalf("column change lost unrelated changes: %#v", p)
	}
	v = url.Values{"row.2.clear_password": {"on"}}
	r = httptest.NewRequest("POST", "/", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := applyGroupForm(r, d, 4); err != nil {
		t.Fatal(err)
	}
	if d.GroupRows[0].Password != "" {
		t.Fatal("explicit password clearing did not work")
	}
}

func TestGroupPreviewShowsEditableRowsWithoutPassword(t *testing.T) {
	data := groupPreviewData{GroupID: 42, Token: "token", SelectedCol: 2, RemainingSeconds: 300, Remaining: 1, Reviewed: true, Errors: 1,
		Headers: []rosterHeader{{Index: 2, Label: "username"}},
		Rows:    []groupDraftRow{{Number: 2, Name: "<test>", Mobile: "bad", Login: "user", Password: "private-password", Problem: "bad", MobileError: "invalid mobile", CanReuse: true, ExistingName: "existing"}}}
	var b bytes.Buffer
	if err := web.NewRenderer().RenderLayout(&b, "panel", "group_preview", web.Page{CSRF: "test-token", Data: data}); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, text := range []string{`name="row.2.name"`, `name="row.2.mobile"`, `name="row.2.login"`, `name="row.2.password"`, `value="reuse:2"`, `value="remove:2"`, "invalid mobile", "&lt;test&gt;", "data-group-draft-seconds"} {
		if !strings.Contains(html, text) {
			t.Errorf("preview missing %q", text)
		}
	}
	if !strings.Contains(html, `data-group-row`) || !strings.Contains(html, `data-group-filter-errors`) || strings.Contains(html, `group-preview-table`) {
		t.Fatal("preview should use responsive cards with an optional error filter")
	}
	for _, text := range []string{`class="group-preview-settings"`, `class="group-row-more"`, `aria-describedby="mobile-error-2"`, `name="action" value="review"`} {
		if !strings.Contains(html, text) {
			t.Errorf("compact preview missing %q", text)
		}
	}
	if strings.Contains(html, "private-password") {
		t.Fatal("preview leaked a password")
	}
	if strings.Contains(html, `formaction="/app/participants/groups/import/commit"`) {
		t.Fatal("invalid draft must not show a final confirmation")
	}
}

func TestPrepareGroupHeadersKeepsUnlabelledCells(t *testing.T) {
	missing, rows := prepareGroupHeaders([][]string{{"student_code"}, {"id-1", "unlabelled-value"}})
	if len(missing) != 2 || len(rows[0]) != 4 || rows[0][2] != "name" || rows[0][3] != "mobile" || rows[1][1] != "unlabelled-value" {
		t.Fatalf("unexpected prepared workbook: %#v %#v", missing, rows)
	}
	d, err := makeRosterDraft(rows, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	initGroupRows(d, defaultRosterLoginColumn(d))
	if d.GroupRows[0].Name != "" || d.GroupRows[0].Mobile != "" || d.GroupRows[0].Login != "id-1" {
		t.Fatalf("missing fields should be editable and blank: %#v", d.GroupRows[0])
	}
}

func TestDraftPasswordVerificationCacheInvalidatesOnChanges(t *testing.T) {
	h1, err := auth.HashPassword("password-one")
	if err != nil {
		t.Fatal(err)
	}
	h2, err := auth.HashPassword("password-two")
	if err != nil {
		t.Fatal(err)
	}
	r := groupDraftRow{Password: "password-one"}
	if !r.matchesPassword(sql.NullString{String: h1, Valid: true}) || !r.passwordCheckValid {
		t.Fatal("matching password was not accepted and cached")
	}
	r.Password = "password-two"
	if r.matchesPassword(sql.NullString{String: h1, Valid: true}) {
		t.Fatal("changed password reused cached verification")
	}
	if !r.matchesPassword(sql.NullString{String: h2, Valid: true}) {
		t.Fatal("changed hash did not invalidate cached verification")
	}
	if r.matchesPassword(sql.NullString{}) {
		t.Fatal("missing stored hash accepted")
	}
}

func TestPrepareHeadersPreservesLastName(t *testing.T) {
	_, rows := prepareGroupHeaders([][]string{{"last_name", "mobile", "username"}, {"Rezai", "09120000000", "student"}})
	d, err := makeRosterDraft(rows, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	initGroupRows(d, defaultRosterLoginColumn(d))
	if !d.HasFirst || !d.HasLast || d.GroupRows[0].Last != "Rezai" || d.GroupRows[0].First != "" {
		t.Fatalf("last name not preserved: %#v", d.GroupRows[0])
	}
}
