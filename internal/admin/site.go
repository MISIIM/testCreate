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

type PlanEdit struct {
	Code         string
	Title        string
	Kind         string
	PriceToman   int64
	MaxExams     int
	MaxPeople    int
	MaxMembers   int
	MaxStorageMB int
	Export       bool
}

type AuditRow struct {
	When   string
	Action string
	Entity string
	After  string
	Actor  string
}

func (a *App) fillOperatorSettings(ctx context.Context, d *settingsData) error {
	open, _ := a.DB.Setting(ctx, "signup_open")
	d.SignupOpen = open != "false"
	maint, _ := a.DB.Setting(ctx, "maintenance")
	d.Maintenance = maint == "true"
	plan, _ := a.DB.Setting(ctx, "default_plan")
	if plan == "" {
		plan = "free"
	}
	d.DefaultPlan = plan
	return a.DB.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT code, title, kind, price_toman, max_active_exams, max_participants_per_exam,
			       COALESCE(max_members,1), max_storage_mb, can_export_results
			  FROM plans ORDER BY price_toman, code`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p PlanEdit
			if err := rows.Scan(&p.Code, &p.Title, &p.Kind, &p.PriceToman, &p.MaxExams, &p.MaxPeople, &p.MaxMembers, &p.MaxStorageMB, &p.Export); err != nil {
				return err
			}
			d.PlanCatalog = append(d.PlanCatalog, p)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		arows, err := tx.QueryContext(ctx, `
			SELECT to_char(created_at AT TIME ZONE 'Asia/Tehran','YYYY-MM-DD HH24:MI'),
			       action, entity, COALESCE(after::text,''), COALESCE((SELECT full_name FROM users WHERE id=actor_id),'')
			  FROM audit_log
			 WHERE action LIKE 'settings.%' OR action LIKE 'plan.%'
			 ORDER BY created_at DESC LIMIT 30`)
		if err != nil {
			return err
		}
		defer arows.Close()
		for arows.Next() {
			var row AuditRow
			if err := arows.Scan(&row.When, &row.Action, &row.Entity, &row.After, &row.Actor); err != nil {
				return err
			}
			d.Audit = append(d.Audit, row)
		}
		return arows.Err()
	})
}

func (a *App) SaveAccess(w http.ResponseWriter, r *http.Request) {
	if a.SaveSetting == nil {
		http.Error(w, "ذخیره تنظیمات در دسترس نیست", http.StatusServiceUnavailable)
		return
	}
	signup := "true"
	if r.FormValue("signup_open") != "true" {
		signup = "false"
	}
	maint := "false"
	if r.FormValue("maintenance") == "true" {
		maint = "true"
	}
	plan := strings.TrimSpace(r.FormValue("default_plan"))
	if plan == "" {
		plan = "free"
	}
	ctx := r.Context()
	ok := false
	_ = a.DB.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var n int
		if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM plans WHERE code=$1 AND is_active`, plan).Scan(&n); e != nil {
			return e
		}
		ok = n == 1
		return nil
	})
	if !ok {
		http.Error(w, "پلن پیش‌فرض نامعتبر است", http.StatusBadRequest)
		return
	}
	for key, val := range map[string]string{"signup_open": signup, "maintenance": maint, "default_plan": plan} {
		if err := a.SaveSetting(ctx, key, val); err != nil {
			a.Log.Error("Failed to save access settings", "key", key, "err", err)
			a.fail(w, r, err)
			return
		}
	}
	_ = a.DB.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		uid := int64(0)
		if u := auth.From(r.Context()); u != nil {
			uid = u.ID
		}
		_, e := tx.ExecContext(ctx, `
			INSERT INTO audit_log (actor_id, actor_role, action, entity, after)
			VALUES ($1,'super_admin','settings.access','site',
			        jsonb_build_object('signup_open',$2::text,'maintenance',$3::text,'default_plan',$4::text))`,
			uid, signup, maint, plan)
		return e
	})
	http.Redirect(w, r, "/admin/settings?ok=access", http.StatusSeeOther)
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func (a *App) SavePlans(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "فرم نامعتبر", http.StatusBadRequest)
		return
	}
	codes := r.Form["code"]
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		for _, code := range codes {
			code = strings.TrimSpace(code)
			if code == "" {
				continue
			}
			prefix := code + "_"
			title := strings.TrimSpace(r.FormValue(prefix + "title"))
			if title == "" || len([]rune(title)) > 40 {
				return fmt.Errorf("عنوان پلن %s نامعتبر است", code)
			}
			price, _ := strconv.ParseInt(r.FormValue(prefix+"price"), 10, 64)
			if price < 0 {
				price = 0
			}
			if price > 1_000_000_000 {
				price = 1_000_000_000
			}
			exams, _ := strconv.Atoi(r.FormValue(prefix + "exams"))
			people, _ := strconv.Atoi(r.FormValue(prefix + "people"))
			members, _ := strconv.Atoi(r.FormValue(prefix + "members"))
			storage, _ := strconv.Atoi(r.FormValue(prefix + "storage"))
			exams = clampInt(exams, 1, 10000)
			people = clampInt(people, 1, 100000)
			members = clampInt(members, 1, 10000)
			storage = clampInt(storage, 1, 1_000_000)
			export := r.FormValue(prefix+"export") == "true"
			res, e := tx.ExecContext(ctx, `
				UPDATE plans SET title=$2, price_toman=$3, max_active_exams=$4,
				       max_participants_per_exam=$5, max_members=$6, max_storage_mb=$7,
				       can_export_results=$8, updated_at=now()
				 WHERE code=$1 AND is_active`,
				code, title, price, exams, people, members, storage, export)
			if e != nil {
				return e
			}
			n, _ := res.RowsAffected()
			if n != 1 {
				return fmt.Errorf("پلن %s پیدا نشد", code)
			}
		}
		uid := int64(0)
		if u := auth.From(r.Context()); u != nil {
			uid = u.ID
		}
		_, e := tx.ExecContext(ctx, `
			INSERT INTO audit_log (actor_id, actor_role, action, entity, after)
			VALUES ($1,'super_admin','settings.plans','plan', jsonb_build_object('count', $2::int))`,
			uid, len(codes))
		return e
	})
	if err != nil {
		a.Log.Error("Failed to save plans", "err", err)
		http.Error(w, "ذخیره پلن‌ها ناموفق: "+err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/settings?ok=plans", http.StatusSeeOther)
}
