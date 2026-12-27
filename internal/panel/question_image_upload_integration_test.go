package panel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestQuestionDialogImageUploadWithCSRFAndBodyLimit(t *testing.T) {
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
	var xid, tenant, user, exam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('test',$1) RETURNING id`, fmt.Sprintf("image-modal-%d", xid)).Scan(&user))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, user)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('test',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("image-modal-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Exam','draft',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam))
	media := t.TempDir()
	a := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer(), MediaDir: media}
	userCtx := &auth.User{ID: user, TenantID: tenant, WorkspaceRole: "owner"}
	svc := &auth.Service{}
	handler := svc.CSRF(http.HandlerFunc(a.CreateQuestion))
	const token = "0123456789abcdef0123456789abcdef"
	makeBody := func(oversize, formToken bool) (*bytes.Buffer, string) {
		t.Helper()
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for k, v := range map[string]string{"type": "descriptive", "score": "1", "body": "question", "image_kind": "described", "image_description": "description"} {
			must(mw.WriteField(k, v))
		}
		if formToken {
			must(mw.WriteField("_csrf", token))
		}
		part, e := mw.CreateFormFile("question_image", "image.png")
		must(e)
		if oversize {
			_, e = io.Copy(part, io.LimitReader(zeroReader{}, 23<<20))
			must(e)
		} else {
			must(png.Encode(part, image.NewRGBA(image.Rect(0, 0, 2, 2))))
		}
		must(mw.Close())
		return &b, mw.FormDataContentType()
	}
	run := func(oversize, modal, csrf, formToken bool) *httptest.ResponseRecorder {
		t.Helper()
		body, typ := makeBody(oversize, formToken)
		r := httptest.NewRequest(http.MethodPost, "/app/exams/1/questions", body)
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r.Header.Set("Content-Type", typ)
		if modal {
			r.Header.Set("X-Question-Dialog", "1")
		}
		if csrf {
			r.Header.Set("X-CSRF-Token", token)
		}
		r.AddCookie(&http.Cookie{Name: "of_csrf", Value: token})
		r = r.WithContext(auth.WithUser(r.Context(), userCtx))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	rejected := run(false, true, false, false)
	if rejected.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF accepted: %d", rejected.Code)
	}
	tooLarge := run(true, true, true, false)
	if tooLarge.Code != http.StatusRequestEntityTooLarge || !strings.HasPrefix(tooLarge.Header().Get("Content-Type"), "application/json") || tooLarge.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("modal oversized: %d %v %s", tooLarge.Code, tooLarge.Header(), tooLarge.Body.String())
	}
	var response map[string]string
	must(json.Unmarshal(tooLarge.Body.Bytes(), &response))
	if response["message"] == "" {
		t.Fatal("missing error message")
	}
	fallback := run(true, false, true, false)
	if fallback.Code != http.StatusRequestEntityTooLarge || !strings.HasPrefix(fallback.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("fallback oversized: %d", fallback.Code)
	}
	success := run(false, true, true, false)
	if success.Code != http.StatusCreated {
		t.Fatalf("valid modal upload: %d %s", success.Code, success.Body.String())
	}
	var id, description string
	must(d.SQL().QueryRow(`SELECT image_file_id,image_description FROM questions WHERE exam_id=$1`, exam).Scan(&id, &description))
	if description != "description" {
		t.Fatalf("description %q", description)
	}
	if _, err = os.Stat(filepath.Join(media, id+".img")); err != nil {
		t.Fatalf("image not stored: %v", err)
	}
	fallbackSuccess := run(false, false, false, true)
	if fallbackSuccess.Code != http.StatusSeeOther {
		t.Fatalf("valid no-script upload: %d %s", fallbackSuccess.Code, fallbackSuccess.Body.String())
	}
	var count int
	must(d.SQL().QueryRow(`SELECT count(*) FROM questions WHERE exam_id=$1`, exam).Scan(&count))
	if count != 2 {
		t.Fatalf("unexpected saved questions: %d", count)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }
