package panel

import (
	"bytes"
	"database/sql"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestValidateImageDescription(t *testing.T) {
	for _, tc := range []struct {
		kind, description, body, want string
		valid                         bool
	}{
		{"described", "  line\nsecond  ", "", "line\nsecond", true},
		{"decorative", "ignored", "A question", "", true},
		{"described", "   ", "A question", "", false},
		{"decorative", "", "", "", false},
		{"", "hello", "text", "", false},
		{"described", strings.Repeat("پ", 5001), "", "", false},
		{"described", strings.Repeat("پ", 5000), "", strings.Repeat("پ", 5000), true},
	} {
		got, msg := validateImageDescription(tc.kind, tc.description, tc.body)
		if (msg == "") != tc.valid || got != tc.want {
			t.Errorf("%q: got %q, %q", tc.kind, got, msg)
		}
	}
}

func TestQuestionImageDescriptionIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 4, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var xid, tenant, other, userID, exam, q int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('test',$1) RETURNING id`, fmt.Sprintf("alt-%d", xid)).Scan(&userID))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, userID)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('alt',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("alt-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("alt-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'accessibility',60,now()-interval '1 hour',now()+interval '1 hour') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam))
	var imageID string
	must(d.SQL().QueryRow(`INSERT INTO files(tenant_id,kind,mime,width_px,height_px,size_bytes,sha256) VALUES($1,'question_image','image/png',1,1,1,decode('aa','hex')) RETURNING id`, tenant).Scan(&imageID))
	must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,image_file_id,score,sort_order) VALUES($1,'descriptive','body','body',$2,1,1) RETURNING id`, exam, imageID).Scan(&q))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer(), MediaDir: t.TempDir()}
	owner := &auth.User{ID: userID, TenantID: tenant, WorkspaceRole: "owner"}
	edit := func(u *auth.User, method string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/app/exams/1/questions/1/image-description", strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r.SetPathValue("question", strconv.FormatInt(q, 10))
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		if method == "GET" {
			app.QuestionImageDescriptionForm(w, r)
		} else {
			app.UpdateQuestionImageDescription(w, r)
		}
		return w
	}
	detail := func() string {
		r := httptest.NewRequest("GET", "/app/exams/1", nil)
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r = r.WithContext(auth.WithUser(r.Context(), owner))
		w := httptest.NewRecorder()
		app.ExamDetail(w, r)
		if w.Code != 200 {
			t.Fatalf("detail: %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if body := detail(); !strings.Contains(body, "توضیح قابل دسترس برای این تصویر ثبت نشده است") || !strings.Contains(body, "افزودن توضیح تصویر") {
		t.Fatal("legacy image is not identified")
	}
	if w := edit(owner, "GET", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "name=\"image_kind\"") {
		t.Fatalf("form: %d %s", w.Code, w.Body.String())
	}
	if w := edit(owner, "POST", url.Values{"image_kind": {"described"}}); w.Code != 200 || !strings.Contains(w.Body.String(), "توضیح قابل فهم") {
		t.Fatalf("missing description accepted: %d", w.Code)
	}
	var current sql.NullString
	must(d.SQL().QueryRow(`SELECT image_description FROM questions WHERE id=$1`, q).Scan(&current))
	if current.Valid {
		t.Fatal("invalid update changed legacy record")
	}
	value := "first line\n<script>second</script>"
	if w := edit(owner, "POST", url.Values{"image_kind": {"described"}, "image_description": {value}}); w.Code != http.StatusSeeOther {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	must(d.SQL().QueryRow(`SELECT image_description FROM questions WHERE id=$1`, q).Scan(&current))
	if !current.Valid || current.String != value {
		t.Fatal("description was not stored")
	}
	if body := detail(); !strings.Contains(body, "aria-describedby=\"image-description-") || strings.Contains(body, "<script>second</script>") || !strings.Contains(body, "&lt;script&gt;second&lt;/script&gt;") {
		t.Fatal("description is missing or unsafe in panel")
	}
	if w := edit(owner, "POST", url.Values{"image_kind": {"decorative"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("decorative: %d", w.Code)
	}
	must(d.SQL().QueryRow(`SELECT image_description FROM questions WHERE id=$1`, q).Scan(&current))
	if !current.Valid || current.String != "" {
		t.Fatal("decorative value incorrect")
	}
	foreign := &auth.User{ID: userID, TenantID: other, WorkspaceRole: "owner"}
	if w := edit(foreign, "POST", url.Values{"image_kind": {"described"}, "image_description": {"changed"}}); w.Code != 404 {
		t.Fatalf("foreign tenant status %d", w.Code)
	}
	viewer := &auth.User{ID: userID, TenantID: tenant, WorkspaceRole: "viewer"}
	if w := edit(viewer, "POST", url.Values{"image_kind": {"described"}, "image_description": {"changed"}}); w.Code != 403 {
		t.Fatalf("viewer status %d", w.Code)
	}
	_, err = d.SQL().Exec(`UPDATE tenants SET status='read_only' WHERE id=$1`, tenant)
	must(err)
	if w := edit(owner, "POST", url.Values{"image_kind": {"described"}, "image_description": {"changed"}}); w.Code != 403 {
		t.Fatalf("read-only tenant status %d", w.Code)
	}
	_, err = d.SQL().Exec(`UPDATE tenants SET status='active' WHERE id=$1`, tenant)
	must(err)
	_, err = d.SQL().Exec(`UPDATE exams SET status='published' WHERE id=$1`, exam)
	must(err)
	if w := edit(owner, "POST", url.Values{"image_kind": {"described"}, "image_description": {"changed"}}); w.Code != 303 {
		t.Fatalf("published without attempts status %d", w.Code)
	}
	_, err = d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'P','p','p',decode('aa','hex'),decode('bb','hex'),'[]',now()+interval '1 hour')`, exam, tenant)
	must(err)
	if w := edit(owner, "POST", url.Values{"image_kind": {"described"}, "image_description": {"locked"}}); w.Code != 409 {
		t.Fatalf("started status %d", w.Code)
	}
	_, err = d.SQL().Exec(`DELETE FROM attempts WHERE exam_id=$1`, exam)
	must(err)
	_, err = d.SQL().Exec(`UPDATE exams SET status='draft' WHERE id=$1`, exam)
	must(err)
	// Exercise a real multipart submission without JavaScript, including file cleanup on validation failure.
	upload := func(kind, description, body string) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"type": "descriptive", "body": body, "score": "1", "image_kind": kind, "image_description": description} {
			must(mw.WriteField(k, v))
		}
		part, e := mw.CreateFormFile("question_image", "a.png")
		must(e)
		must(png.Encode(part, image.NewRGBA(image.Rect(0, 0, 2, 2))))
		must(mw.Close())
		r := httptest.NewRequest("POST", "/app/exams/1/questions", &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r = r.WithContext(auth.WithUser(r.Context(), owner))
		w := httptest.NewRecorder()
		app.CreateQuestion(w, r)
		return w
	}
	if w := upload("described", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "توضیح قابل فهم") {
		t.Fatalf("invalid upload: %d %s", w.Code, w.Body.String())
	}
	entries, e := os.ReadDir(app.MediaDir)
	must(e)
	if len(entries) != 0 {
		t.Fatal("invalid image left an uploaded file")
	}
	if w := upload("decorative", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "متن سؤال") {
		t.Fatalf("empty decorative upload: %d", w.Code)
	}
	if w := upload("described", "chart description", ""); w.Code != http.StatusSeeOther {
		t.Fatalf("image upload: %d %s", w.Code, w.Body.String())
	}
	var description string
	must(d.SQL().QueryRow(`SELECT image_description FROM questions WHERE exam_id=$1 AND id<>$2`, exam, q).Scan(&description))
	if description != "chart description" {
		t.Fatal("upload description lost")
	}
	// An image-only question without metadata remains explicitly unknown,
	// rather than being incorrectly marked as decorative.
	if w := upload("", "", ""); w.Code != http.StatusSeeOther {
		t.Fatalf("optional image description: %d %s", w.Code, w.Body.String())
	}
	var unknown sql.NullString
	must(d.SQL().QueryRow(`SELECT image_description FROM questions WHERE exam_id=$1 AND body_html_clean='' AND image_description IS NULL`, exam).Scan(&unknown))
	if unknown.Valid {
		t.Fatal("image without description was marked decorative")
	}
}
