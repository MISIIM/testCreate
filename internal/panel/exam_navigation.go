package panel

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"

	"github.com/misiim/omegaform/internal/db"
)

// The row update is conditional on draft state, serializing with publication
// and attempt creation. Existing attempts are never reconfigured.
func (a *App) UpdateExamNavigation(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "ویرایش تنظیم بازگشت", u.CanOperate()) {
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
	value := r.FormValue("allow_back")
	if value != "yes" && value != "no" {
		a.fail(w, r, 400, "تنظیم بازگشت معتبر نیست.")
		return
	}
	updated := false
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE exams SET settings=jsonb_set(COALESCE(settings,'{}'::jsonb),'{allow_back}',to_jsonb($1::boolean),true),updated_at=now() WHERE id=$2 AND tenant_id=$3 AND status='draft' AND deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM attempts WHERE exam_id=$2)`, value == "yes", id, u.TenantID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		updated = n == 1
		return err
	})
	if err != nil {
		a.Log.Error("Failed to update exam navigation", "err", err)
		a.fail(w, r, 500, "ذخیره تنظیمات ناموفق بود.")
		return
	}
	if !updated {
		a.fail(w, r, 409, "تنظیم بازگشت فقط برای پیش‌نویس بدون شرکت‌کننده قابل تغییر است.")
		return
	}
	a.logAudit(r.Context(), u, "exam.navigation.update", "exam", id)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?navigation=saved", id), http.StatusSeeOther)
}
