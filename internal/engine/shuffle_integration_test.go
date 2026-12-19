package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestShuffleSettingControlsNewAttempt(t *testing.T) {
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
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('shuffle',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("shuffle-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'test','published',60,now()-interval '1 hour',now()+interval '1 hour','{"shuffle":false,"show_result":false,"allow_back":false,"monitor_mode":"terminate","monitor_limit":0}') RETURNING id`, tenant, code).Scan(&exam))
	var ids []int64
	for i := 1; i <= 3; i++ {
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order,options) VALUES($1,'single_choice','Q','Q',1,$2,'[{"id":"a","text":"A"},{"id":"b","text":"B"},{"id":"c","text":"C"}]') RETURNING id`, exam, i).Scan(&id))
		ids = append(ids, id)
	}
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	e, err := app.resolve(context.Background(), code)
	must(err)
	if e.ShowResult {
		t.Fatal("hidden result setting ignored")
	}
	start := func(ident string) {
		t.Helper()
		v := url.Values{"name": {"Participant"}, "identifier": {ident}}
		r := httptest.NewRequest("POST", "/e/"+code+"/start", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("code", code)
		w := httptest.NewRecorder()
		app.Start(w, r)
		if w.Code != 303 || !strings.HasSuffix(w.Header().Get("Location"), "/take") {
			t.Fatalf("start: %d %s", w.Code, w.Header().Get("Location"))
		}
	}
	start("first")
	var back bool
	must(d.SQL().QueryRow(`SELECT allow_back FROM attempts WHERE exam_id=$1 AND participant_identifier='first'`, exam).Scan(&back))
	if back {
		t.Fatal("forward-only setting was not snapshotted")
	}
	var monitor string
	var monitorLimit int
	must(d.SQL().QueryRow(`SELECT monitor_mode,monitor_limit FROM attempts WHERE exam_id=$1 AND participant_identifier='first'`, exam).Scan(&monitor, &monitorLimit))
	if monitor != "terminate" || monitorLimit != 0 {
		t.Fatalf("monitor snapshot %s %d", monitor, monitorLimit)
	}
	var orderJSON, optionsJSON []byte
	must(d.SQL().QueryRow(`SELECT question_order,option_order FROM attempts WHERE exam_id=$1 AND participant_identifier='first'`, exam).Scan(&orderJSON, &optionsJSON))
	var order []int64
	var options map[string][]string
	must(json.Unmarshal(orderJSON, &order))
	must(json.Unmarshal(optionsJSON, &options))
	if !reflect.DeepEqual(order, ids) {
		t.Fatalf("shuffle disabled but order changed: %v, want %v", order, ids)
	}
	for _, id := range ids {
		if !reflect.DeepEqual(options[strconv.FormatInt(id, 10)], []string{"a", "b", "c"}) {
			t.Fatalf("options were shuffled: %v", options)
		}
	}
	// A historical exam without the setting keeps the previous randomized default.
	_, err = d.SQL().Exec(`UPDATE exams SET settings='{}' WHERE id=$1`, exam)
	must(err)
	must(d.InScope(context.Background(), db.Scope{TenantID: tenant}, func(ctx context.Context, tx *sql.Tx) error {
		return lockAndValidateExamStart(ctx, tx, e, "other", "P", "")
	}))
	if e.MonitorMode != "count" || e.MonitorLimit != 3 {
		t.Fatal("old monitoring defaults changed")
	}
	if !e.Shuffle || !e.AllowBack {
		t.Fatal("missing settings should retain historical defaults")
	}
	must(d.SQL().QueryRow(`SELECT allow_back FROM attempts WHERE exam_id=$1 AND participant_identifier='first'`, exam).Scan(&back))
	if back {
		t.Fatal("attempt snapshot changed")
	}
}
