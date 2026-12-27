package panel

import (
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

func TestQuestionImageScopedToAttempt(t *testing.T) {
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
	var xid, tenant, other, exam, otherExam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	otherCode := fmt.Sprintf("%08d", (xid+10000000)%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('media',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("media-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("media-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	for _, v := range []struct {
		tenant int64
		code   string
		out    *int64
	}{{tenant, code, &exam}, {other, otherCode, &otherExam}} {
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'image','published',60,now()-interval '1 hour',now()+interval '1 hour') RETURNING id`, v.tenant, v.code).Scan(v.out))
	}
	var file, otherFile string
	for _, v := range []struct {
		tenant, exam int64
		out          *string
	}{{tenant, exam, &file}, {other, otherExam, &otherFile}} {
		must(d.SQL().QueryRow(`INSERT INTO files(tenant_id,kind,mime,width_px,height_px,size_bytes,sha256) VALUES($1,'question_image','image/png',1,1,4,decode('aa','hex')) RETURNING id`, v.tenant).Scan(v.out))
		_, err := d.SQL().Exec(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,image_file_id,score,sort_order) VALUES($1,'descriptive','Q','Q',$2,1,1)`, v.exam, *v.out)
		must(err)
	}
	token := "media-token"
	h := sha256.Sum256([]byte(token))
	_, err = d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'P','ident','ident',decode('aa','hex'),$3,'[]',now()+interval '1 hour')`, exam, tenant, h[:])
	must(err)
	dir := t.TempDir()
	must(os.WriteFile(filepath.Join(dir, file+".img"), []byte("test image"), 0600))
	must(os.WriteFile(filepath.Join(dir, otherFile+".img"), []byte("other"), 0600))
	app := &App{DB: d, MediaDir: dir, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	request := func(id, examCode, cookie string, user *auth.User) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "/media/"+id+"?code="+examCode, nil)
		r.SetPathValue("id", id)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "of_att_" + strings.ToLower(examCode), Value: cookie})
		}
		if user != nil {
			r = r.WithContext(auth.WithUser(r.Context(), user))
		}
		w := httptest.NewRecorder()
		app.ServeQuestionImage(w, r)
		return w
	}
	for _, tc := range []struct {
		name, id, code, token string
		user                  *auth.User
		want                  int
	}{
		{"valid", file, code, token, nil, 200}, {"missing cookie", file, code, "", nil, 404}, {"wrong token", file, code, "wrong", nil, 404}, {"cross exam", otherFile, code, token, nil, 404}, {"wrong code", file, otherCode, token, nil, 404}, {"panel owner", file, "", "", &auth.User{TenantID: tenant}, 200}, {"panel other", file, "", "", &auth.User{TenantID: other}, 404}, {"participant logged in elsewhere", file, code, token, &auth.User{TenantID: other}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(tc.id, tc.code, tc.token, tc.user)
			if w.Code != tc.want {
				t.Fatalf("got %d want %d", w.Code, tc.want)
			}
			if tc.want == 200 && w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing nosniff")
			}
		})
	}
	_, err = d.SQL().Exec(`UPDATE exams SET status='closed' WHERE id=$1`, exam)
	must(err)
	if w := request(file, code, token, nil); w.Code != 404 {
		t.Fatalf("closed exam image status %d", w.Code)
	}
}
