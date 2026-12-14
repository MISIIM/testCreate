package admin

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
)

// reqRow یک درخواست ارتقای پلن.
type reqRow struct {
	ID       int64
	TenantID int64
	Tenant   string
	Mobile   string
	PlanCode string
	PlanText string
	Note     string
	Status   string
	Created  string
}

type reqData struct {
	Rows    []reqRow
	Pending int
	Done    string
}

// Requests فهرست درخواست‌های ارتقا.
func (a *App) Requests(w http.ResponseWriter, r *http.Request) {
	d := reqData{Done: r.URL.Query().Get("ok")}
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, `
			SELECT r.id, r.tenant_id, t.name, COALESCE(u.mobile, '-'),
			       r.plan_code, COALESCE(p.title, r.plan_code), r.note, r.status,
			       to_char(r.created_at, 'YYYY-MM-DD HH24:MI')
			  FROM upgrade_requests r
			  JOIN tenants t ON t.id = r.tenant_id
			  LEFT JOIN users u ON u.id = r.user_id
			  LEFT JOIN plans p ON p.code = r.plan_code
			 ORDER BY (r.status = 'pending') DESC, r.id DESC
			 LIMIT 100`)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var x reqRow
			if e := rows.Scan(&x.ID, &x.TenantID, &x.Tenant, &x.Mobile, &x.PlanCode,
				&x.PlanText, &x.Note, &x.Status, &x.Created); e != nil {
				return e
			}
			if x.Status == "pending" {
				d.Pending++
			}
			d.Rows = append(d.Rows, x)
		}
		return nil
	})
	if err != nil {
		a.Log.Error("Failed to list requests", "err", err)
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "admin_requests", "درخواست‌های ارتقا — پنل مدیر",
		"تأیید یا رد درخواست ارتقای پلن مشتریان.", d)
}

// ResolveRequest تأیید یا رد یک درخواست.
func (a *App) ResolveRequest(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "شناسه نامعتبر", http.StatusBadRequest)
		return
	}
	action := strings.TrimSpace(r.FormValue("action"))
	actor := auth.From(r.Context())

	err = a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var tenantID int64
		var code, status string
		if e := tx.QueryRowContext(ctx,
			`SELECT tenant_id, plan_code, status FROM upgrade_requests WHERE id = $1 FOR UPDATE`,
			id).Scan(&tenantID, &code, &status); e != nil {
			return fmt.Errorf("درخواست پیدا نشد: %w", e)
		}
		if status != "pending" {
			return fmt.Errorf("این درخواست قبلاً بررسی شده است")
		}

		if action == "approve" {
			var planID int64
			var days int
			if e := tx.QueryRowContext(ctx,
				`SELECT id, duration_days FROM plans WHERE code = $1 AND is_active`,
				code).Scan(&planID, &days); e != nil {
				return fmt.Errorf("پلن ناموجود: %w", e)
			}
			if _, e := tx.ExecContext(ctx, `
				UPDATE tenants
				   SET plan_id = $2,
				       plan_expires_at = CASE
				           WHEN (SELECT kind FROM plans WHERE id = $2) = 'paid'
				           THEN now() + ($3::int || ' days')::interval
				           ELSE NULL END
				 WHERE id = $1`, tenantID, planID, days); e != nil {
				return e
			}
			status = "approved"
		} else {
			status = "rejected"
		}

		if _, e := tx.ExecContext(ctx, `
			UPDATE upgrade_requests
			   SET status = $2, resolved_at = now(), resolved_by = $3
			 WHERE id = $1`, id, status, actor.ID); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `
			INSERT INTO audit_log (actor_id, actor_role, tenant_id, action, entity, entity_id, after)
			VALUES ($1,'super_admin',$2,'plan.request.'||$3,'upgrade_request',$4,
			        jsonb_build_object('plan',$5::text,'status',$3::text))`,
			actor.ID, tenantID, status, id, code)
		return e
	})
	if err != nil {
		a.Log.Error("Failed to review request", "err", err)
		http.Redirect(w, r, "/admin/requests?err=1", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/requests?ok="+action, http.StatusSeeOther)
}
