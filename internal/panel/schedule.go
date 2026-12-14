package panel

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"

	"github.com/misiim/omegaform/internal/db"
)

// UpdateSchedule changes an exam's start/end only while it remains a draft.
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

	starts, err := parseWhen(r.FormValue("starts_date"), r.FormValue("starts_time"), "")
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?schedule=invalid", id), http.StatusSeeOther)
		return
	}
	ends, err := parseWhen(r.FormValue("ends_date"), r.FormValue("ends_time"), "")
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?schedule=invalid", id), http.StatusSeeOther)
		return
	}
	if !ends.After(starts) {
		http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?schedule=range", id), http.StatusSeeOther)
		return
	}

	updated := false
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, `UPDATE exams SET starts_at=$1, ends_at=$2, updated_at=now()
			WHERE id=$3 AND tenant_id=$4 AND status='draft' AND deleted_at IS NULL`, starts, ends, id, u.TenantID)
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
