package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/misiim/omegaform/internal/db"
)

func parseMonitor(mode, limit string) (string, int, error) {
	if mode == "" {
		mode = "count"
	}
	if mode != "off" && mode != "count" && mode != "terminate" {
		return mode, 0, fmt.Errorf("invalid monitoring mode")
	}
	if limit == "" {
		limit = "3"
	}
	n, err := strconv.Atoi(limit)
	if err != nil || n < 0 || n > 100 {
		return mode, 0, fmt.Errorf("invalid exit limit")
	}
	return mode, n, nil
}
func readMonitor(settings []byte) (string, int) {
	var value struct {
		Mode  string `json:"monitor_mode"`
		Limit *int   `json:"monitor_limit"`
	}
	_ = json.Unmarshal(settings, &value)
	l := "3"
	if value.Limit != nil {
		l = strconv.Itoa(*value.Limit)
	}
	mode, n, err := parseMonitor(value.Mode, l)
	if err != nil {
		return "count", 3
	}
	return mode, n
}
func (a *App) UpdateExamMonitoring(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "ویرایش نظارت آزمون", u.CanOperate()) {
		return
	}
	limits, err := a.LimitsOf(r.Context(), u.TenantID)
	if err != nil || !limits.CanWrite() {
		a.fail(w, r, 403, "پلن فعلی اجازه تغییر آزمون را نمی‌دهد.")
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	mode, limit, err := parseMonitor(r.FormValue("monitor_mode"), r.FormValue("monitor_limit"))
	if err != nil {
		a.fail(w, r, 400, "تنظیمات نظارت معتبر نیست.")
		return
	}
	updated := false
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE exams SET settings=jsonb_set(jsonb_set(COALESCE(settings,'{}'::jsonb),'{monitor_mode}',to_jsonb($1::text),true),'{monitor_limit}',to_jsonb($2::int),true),updated_at=now() WHERE id=$3 AND tenant_id=$4 AND status='draft' AND deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM attempts WHERE exam_id=$3)`, mode, limit, id, u.TenantID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		updated = n == 1
		return err
	})
	if err != nil {
		a.Log.Error("Failed to update exam monitoring", "err", err)
		a.fail(w, r, 500, "ذخیره تنظیمات نظارت ناموفق بود.")
		return
	}
	if !updated {
		a.fail(w, r, 409, "تنظیم نظارت فقط برای پیش‌نویس بدون شرکت‌کننده قابل تغییر است.")
		return
	}
	a.logAudit(r.Context(), u, "exam.monitoring.update", "exam", id)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?monitoring=saved", id), http.StatusSeeOther)
}
