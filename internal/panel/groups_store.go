package panel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

var (
	errGroupReview   = errors.New("بعضی افراد اطلاعات ورود متعارض دارند؛ ابتدا در صفحه گروه برای آن‌ها نام کاربری و رمز مشترک تعیین کنید")
	errGroupConflict = errors.New("نام کاربری یا موبایل با فهرست فعلی آزمون تداخل دارد؛ فهرست آزمون تغییر نکرد")
	errGroupFull     = errors.New("تعداد شرکت‌کنندگان از ظرفیت آزمون یا سقف مجاز بیشتر است")
	errGroupAttempt  = errors.New("فهرست این آزمون شامل تلاش ثبت‌شده است؛ برای حفظ دسترسی و نتیجه، تغییر یا حذف آن شرکت‌کننده ممکن نیست")
	errExamStarted   = errors.New("آزمون شروع شده است؛ برای اعمال تغییرات از همگام‌سازی دستی استفاده کنید")
)

// InitializeLegacyGroups migrates every active tenant after the schema upgrade.
// Each tenant is isolated in its own RLS-scoped transaction; a failed tenant
// can safely retry on the next startup or the first visit to the groups page.
func InitializeLegacyGroups(ctx context.Context, database *db.DB) error {
	var tenantIDs []int64
	if err := database.InAdminTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM tenants WHERE deleted_at IS NULL ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			tenantIDs = append(tenantIDs, id)
		}
		return rows.Err()
	}); err != nil {
		return err
	}
	var failures []error
	for _, id := range tenantIDs {
		if err := database.InScope(ctx, db.Scope{TenantID: id}, func(ctx context.Context, tx *sql.Tx) error { return migrateLegacyGroups(ctx, tx, id) }); err != nil {
			failures = append(failures, fmt.Errorf("tenant %d: %w", id, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(failures...)
}

// lockGroupTenant serializes group mutations and the exam roster they generate.
func lockGroupTenant(ctx context.Context, tx *sql.Tx, tenantID int64) error {
	var id int64
	return tx.QueryRowContext(ctx, `SELECT id FROM tenants WHERE id=$1 FOR UPDATE`, tenantID).Scan(&id)
}

// migrateLegacyGroups is run once per tenant in the caller's RLS-scoped transaction.
// Old exam credentials, answers, and attempts are never overwritten or removed.
func migrateLegacyGroups(ctx context.Context, tx *sql.Tx, tenantID int64) error {
	if err := lockGroupTenant(ctx, tx, tenantID); err != nil {
		return err
	}
	var done bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM participant_group_migrations WHERE tenant_id=$1)`, tenantID).Scan(&done); err != nil {
		return err
	}
	if done {
		return nil
	}
	statements := []string{
		`INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash,needs_review)
		 SELECT tenant_id,full_name,mobile,identifier,password_hash, n>1 OR password_hash IS NULL OR password_hash=''
		 FROM (SELECT r.*,count(*) OVER (PARTITION BY r.tenant_id,r.mobile) AS n,
		 row_number() OVER (PARTITION BY r.tenant_id,r.mobile ORDER BY r.id) AS rn
		 FROM exam_roster r JOIN exams e ON e.id=r.exam_id AND e.tenant_id=r.tenant_id
		 WHERE r.tenant_id=$1 AND e.deleted_at IS NULL) x WHERE rn=1
		 ON CONFLICT (tenant_id,mobile) DO NOTHING`,
		`INSERT INTO participant_groups(tenant_id,name,legacy_exam_id)
		 SELECT e.tenant_id,'فهرست قبلی — '||e.title,e.id FROM exams e
		 WHERE e.tenant_id=$1 AND e.deleted_at IS NULL AND EXISTS(SELECT 1 FROM exam_roster r WHERE r.exam_id=e.id AND r.tenant_id=e.tenant_id)
		 ON CONFLICT (tenant_id,legacy_exam_id) DO NOTHING`,
		`INSERT INTO participant_group_members(tenant_id,group_id,participant_id)
		 SELECT DISTINCT r.tenant_id,g.id,p.id FROM exam_roster r
		 JOIN participant_groups g ON g.tenant_id=r.tenant_id AND g.legacy_exam_id=r.exam_id
		 JOIN participant_profiles p ON p.tenant_id=r.tenant_id AND p.mobile=r.mobile
		 WHERE r.tenant_id=$1 ON CONFLICT DO NOTHING`,
		`INSERT INTO exam_participant_groups(tenant_id,exam_id,group_id)
		 SELECT tenant_id,legacy_exam_id,id FROM participant_groups WHERE tenant_id=$1 AND legacy_exam_id IS NOT NULL
		 ON CONFLICT DO NOTHING`,
		`UPDATE exam_roster r SET group_participant_id=p.id,legacy_credential=true
		 FROM participant_profiles p,participant_groups g
		 WHERE r.tenant_id=$1 AND p.tenant_id=r.tenant_id AND p.mobile=r.mobile
		 AND g.tenant_id=r.tenant_id AND g.legacy_exam_id=r.exam_id AND r.group_participant_id IS NULL`,
		`INSERT INTO participant_group_migrations(tenant_id) VALUES($1)`,
	}
	for _, q := range statements {
		if _, err := tx.ExecContext(ctx, q, tenantID); err != nil {
			return fmt.Errorf("legacy groups: %w", err)
		}
	}
	return nil
}

type desiredParticipant struct {
	ID               int64
	Name, Mobile     string
	Identifier, Hash sql.NullString
	Review           bool
}

// syncGroupExam requires the tenant lock. A frozen exam changes only when the
// organizer explicitly requests a sync. Legacy credentials remain untouched.
func syncGroupExam(ctx context.Context, tx *sql.Tx, tenantID, examID int64, force bool) error {
	var upcoming bool
	if err := tx.QueryRowContext(ctx, `SELECT starts_at > clock_timestamp() FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL FOR UPDATE`, examID, tenantID).Scan(&upcoming); err != nil {
		return err
	}
	if !upcoming && !force {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT p.id,p.full_name,p.mobile,p.identifier,p.password_hash,p.needs_review
	 FROM exam_participant_groups eg JOIN participant_group_members gm ON gm.group_id=eg.group_id AND gm.tenant_id=eg.tenant_id
	 JOIN participant_profiles p ON p.id=gm.participant_id AND p.tenant_id=gm.tenant_id
	 WHERE eg.exam_id=$1 AND eg.tenant_id=$2 ORDER BY p.id`, examID, tenantID)
	if err != nil {
		return err
	}
	var wanted []desiredParticipant
	ids := map[int64]bool{}
	for rows.Next() {
		var p desiredParticipant
		if err := rows.Scan(&p.ID, &p.Name, &p.Mobile, &p.Identifier, &p.Hash, &p.Review); err != nil {
			rows.Close()
			return err
		}
		wanted = append(wanted, p)
		ids[p.ID] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	// Remove only roster entries that originated from groups and no longer have
	// any connected group. Independent entries and exam attempts are preserved.
	oldRows, err := tx.QueryContext(ctx, `SELECT r.id,r.group_participant_id,EXISTS(SELECT 1 FROM attempts a WHERE a.exam_id=r.exam_id AND a.tenant_id=r.tenant_id AND a.participant_identifier=r.identifier) FROM exam_roster r WHERE r.exam_id=$1 AND r.tenant_id=$2 AND r.group_participant_id IS NOT NULL`, examID, tenantID)
	if err != nil {
		return err
	}
	var remove []int64
	for oldRows.Next() {
		var rid, pid int64
		var hasAttempt bool
		if err := oldRows.Scan(&rid, &pid, &hasAttempt); err != nil {
			oldRows.Close()
			return err
		}
		if !ids[pid] {
			if hasAttempt {
				oldRows.Close()
				return errGroupAttempt
			}
			remove = append(remove, rid)
		}
	}
	if err := oldRows.Err(); err != nil {
		oldRows.Close()
		return err
	}
	oldRows.Close()
	for _, id := range remove {
		if _, err := tx.ExecContext(ctx, `DELETE FROM exam_roster WHERE id=$1 AND tenant_id=$2`, id, tenantID); err != nil {
			return err
		}
	}
	for _, p := range wanted {
		var id int64
		var legacy, hasAttempt bool
		var oldIdent, oldHash string
		err := tx.QueryRowContext(ctx, `SELECT r.id,r.legacy_credential,r.identifier,COALESCE(r.password_hash,''),EXISTS(SELECT 1 FROM attempts a WHERE a.exam_id=r.exam_id AND a.tenant_id=r.tenant_id AND a.participant_identifier=r.identifier) FROM exam_roster r WHERE r.exam_id=$1 AND r.tenant_id=$2 AND r.group_participant_id=$3`, examID, tenantID, p.ID).Scan(&id, &legacy, &oldIdent, &oldHash, &hasAttempt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && legacy {
			continue
		}
		if p.Review || !p.Identifier.Valid || p.Identifier.String == "" || !p.Hash.Valid || p.Hash.String == "" {
			return errGroupReview
		}
		if err == nil && hasAttempt && (oldIdent != p.Identifier.String || oldHash != p.Hash.String) {
			return errGroupAttempt
		}
		if errors.Is(err, sql.ErrNoRows) {
			_, err = tx.ExecContext(ctx, `INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash,group_participant_id) VALUES($1,$2,$3,$4,$5,$6,$7)`, tenantID, examID, p.Name, p.Mobile, p.Identifier.String, p.Hash.String, p.ID)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE exam_roster SET full_name=$3,mobile=$4,identifier=$5,password_hash=$6 WHERE id=$1 AND tenant_id=$2`, id, tenantID, p.Name, p.Mobile, p.Identifier.String, p.Hash.String)
		}
		if err != nil {
			return fmt.Errorf("%w: %v", errGroupConflict, err)
		}
	}
	// The engine uses normalized identifiers for attempt uniqueness; distinct
	// spelling must not accidentally merge two people in the same exam.
	identRows, err := tx.QueryContext(ctx, `SELECT identifier FROM exam_roster WHERE tenant_id=$1 AND exam_id=$2`, tenantID, examID)
	if err != nil {
		return err
	}
	seenIdentifiers := map[string]bool{}
	for identRows.Next() {
		var ident string
		if err := identRows.Scan(&ident); err != nil {
			identRows.Close()
			return err
		}
		norm := auth.NormalizeExamIdentifier(ident)
		if norm == "" || seenIdentifiers[norm] {
			identRows.Close()
			return errGroupConflict
		}
		seenIdentifiers[norm] = true
	}
	if err := identRows.Err(); err != nil {
		identRows.Close()
		return err
	}
	identRows.Close()
	var count, limit int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM exam_roster WHERE tenant_id=$1 AND exam_id=$2), (SELECT CASE WHEN state='free' AND plan_code='trial' THEN (SELECT max_participants_per_exam FROM plans WHERE code='free') ELSE max_participants_per_exam END FROM v_tenant_effective_plan WHERE tenant_id=$1)`, tenantID, examID).Scan(&count, &limit); err != nil {
		return err
	}
	if count > rosterMaxRows || (limit > 0 && count > limit) {
		return errGroupFull
	}
	var hasGroups bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM exam_participant_groups WHERE tenant_id=$1 AND exam_id=$2)`, tenantID, examID).Scan(&hasGroups); err != nil {
		return err
	}
	// An attached empty group must not leave an exam open to everyone.
	// Detaching the last group never silently reopens access either.
	if hasGroups {
		if _, err := tx.ExecContext(ctx, `UPDATE exams SET settings=jsonb_set(COALESCE(settings,'{}'::jsonb),'{access_mode}','"password"'::jsonb,true) WHERE id=$1 AND tenant_id=$2`, examID, tenantID); err != nil {
			return err
		}
	}
	if !force {
		if err := tx.QueryRowContext(ctx, `SELECT starts_at > clock_timestamp() FROM exams WHERE id=$1`, examID).Scan(&upcoming); err != nil {
			return err
		}
		if !upcoming {
			return errExamStarted
		}
	}
	return nil
}

func syncGroupUpcoming(ctx context.Context, tx *sql.Tx, tenantID, groupID int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT e.id FROM exam_participant_groups eg JOIN exams e ON e.id=eg.exam_id AND e.tenant_id=eg.tenant_id WHERE eg.tenant_id=$1 AND eg.group_id=$2 AND e.deleted_at IS NULL AND e.starts_at>clock_timestamp() ORDER BY e.id`, tenantID, groupID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range ids {
		if err := syncGroupExam(ctx, tx, tenantID, id, false); err != nil {
			return err
		}
	}
	return nil
}
