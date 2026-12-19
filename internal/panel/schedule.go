package panel

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"time"

	"github.com/misiim/omegaform/internal/db"
)

// UpdateSchedule changes entry times for draft, published, or closed exams. Existing attempt deadlines remain unchanged.
func (a *App) UpdateSchedule(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "ویرایش زمان‌بندی آزمون", u.CanOperate()) {
		return
	}
	lim, limitErr := a.LimitsOf(r.Context(), u.TenantID)
	if limitErr != nil || !lim.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "پلن فعلی اجازه تغییر آزمون را نمی‌دهد.")
		return
	}
	id, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "آزمون یافت نشد.")
		return
	}

	values := map[string]string{
		"starts_date": r.FormValue("starts_date"), "starts_time": r.FormValue("starts_time"),
		"ends_date": r.FormValue("ends_date"), "ends_time": r.FormValue("ends_time"),
	}
	starts, ends, errs := validateSchedule(values["starts_date"], values["starts_time"], "", values["ends_date"], values["ends_time"], "")
	if !errs.Empty() {
		a.renderExamDetail(w, r, errs, values)
		return
	}

	updated := false
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, `UPDATE exams SET starts_at=$1, ends_at=$2, updated_at=now()
			WHERE id=$3 AND tenant_id=$4 AND status IN ('draft','published','closed') AND deleted_at IS NULL`, starts, ends, id, u.TenantID)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		updated = n == 1
		return e
	})
	if err != nil {
		a.Log.Error("Failed to edit exam schedule", "err", err)
		a.fail(w, r, http.StatusInternalServerError, "ذخیره زمان‌بندی ناموفق بود.")
		return
	}
	if !updated {
		http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?schedule=locked", id), http.StatusSeeOther)
		return
	}
	a.logAudit(r.Context(), u, "exam.schedule.update", "exam", id)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?schedule=saved", id), http.StatusSeeOther)
}

// Shared validation keeps both start/end components attached to their error,
// and only checks the range when both values were parsed successfully.
func validateSchedule(startDate, startTime, startLegacy, endDate, endTime, endLegacy string) (time.Time, time.Time, Errors) {
	starts, startErr := parseWhen(startDate, startTime, startLegacy)
	ends, endErr := parseWhen(endDate, endTime, endLegacy)
	var errs Errors
	if startErr != nil {
		errs.Add("starts", "تاریخ/ساعت شروع معتبر نیست (نمونه: ۱۴۰۴/۰۹/۱۲ و ۰۹:۳۰).")
	}
	if endErr != nil {
		errs.Add("ends", "تاریخ/ساعت پایان معتبر نیست (نمونه: ۱۴۰۴/۰۹/۱۲ و ۰۹:۳۰).")
	}
	if startErr == nil && endErr == nil && !ends.After(starts) {
		errs.Add("ends", "زمان پایان باید بعد از زمان شروع باشد.")
	}
	return starts, ends, errs
}
