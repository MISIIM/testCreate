package engine

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/misiim/omegaform/internal/db"
)

func TestStateQuestionImageDescriptions(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 4, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var xid, tenant, exam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('exam images',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("engine-image-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'image test','published',60,now()-interval '1 hour',now()+interval '1 hour') RETURNING id`, tenant, code).Scan(&exam))
	var imageID string
	must(d.SQL().QueryRow(`INSERT INTO files(tenant_id,kind,mime,width_px,height_px,size_bytes,sha256) VALUES($1,'question_image','image/png',1,1,1,decode('aa','hex')) RETURNING id`, tenant).Scan(&imageID))
	var ids []int64
	for i, desc := range []any{"Line 1\nLine 2", "", nil} {
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,image_file_id,image_description,score,sort_order) VALUES($1,'descriptive','body','body',$2,$3,1,$4) RETURNING id`, exam, imageID, desc, i).Scan(&id))
		ids = append(ids, id)
	}
	order, err := json.Marshal(ids)
	must(err)
	token := "image-test-token"
	hash := sha256.Sum256([]byte(token))
	mustExec := func(query string, args ...any) { t.Helper(); _, e := d.SQL().Exec(query, args...); must(e) }
	mustExec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'Participant','id','id',decode('aa','hex'),$3,$4,now()+interval '1 hour')`, exam, tenant, hash[:], string(order))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r := httptest.NewRequest("GET", "/e/"+code+"/state", nil)
	r.SetPathValue("code", code)
	r.AddCookie(&http.Cookie{Name: attemptCookie(code), Value: token})
	w := httptest.NewRecorder()
	app.State(w, r)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Questions []struct {
			ImageURL         string  `json:"image_url"`
			ImageDescription *string `json:"image_description"`
		} `json:"questions"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &response))
	if len(response.Questions) != 3 {
		t.Fatalf("questions: %s", w.Body.String())
	}
	if response.Questions[0].ImageDescription == nil || *response.Questions[0].ImageDescription != "Line 1\nLine 2" {
		t.Fatal("informative description lost")
	}
	if response.Questions[1].ImageDescription == nil || *response.Questions[1].ImageDescription != "" {
		t.Fatal("decorative state lost")
	}
	if response.Questions[2].ImageDescription != nil {
		t.Fatal("legacy state should be null")
	}
	for _, q := range response.Questions {
		if q.ImageURL != "/media/"+imageID+"?code="+code {
			t.Fatalf("unexpected image URL: %s", q.ImageURL)
		}
	}
}
