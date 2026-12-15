package engine

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
	"github.com/misiim/omegaform/internal/db"
)

// A bounded sweep discovers only tenant IDs from the existing public index;
// all attempt access and grading remain inside the tenant's RLS scope.
const expiryTenantPage = 64
const expiryPerTenant = 10
const expiryInterval = 10 * time.Second

func (a *App) expirySweep(ctx context.Context, after int64) (int64, int, error) {
	return a.expirySweepWithBackoff(ctx, after, make(map[int64]time.Time))
}

// A failed attempt is skipped temporarily so it cannot indefinitely block
// other expired attempts belonging to the same tenant. The cache is bounded.
func (a *App) expirySweepWithBackoff(ctx context.Context, after int64, failed map[int64]time.Time) (int64, int, error) {
	now := time.Now()
	excluded := []int64{}
	for id, until := range failed {
		if !now.Before(until) {
			delete(failed, id)
		} else {
			excluded = append(excluded, id)
		}
	}
	var tenants []int64
	err := a.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT tenant_id FROM exam_public_index WHERE tenant_id>$1 ORDER BY tenant_id LIMIT $2`, after, expiryTenantPage)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			tenants = append(tenants, id)
		}
		return rows.Err()
	})
	if err != nil {
		return after, 0, err
	}
	if len(tenants) == 0 {
		return 0, 0, nil
	}
	count := 0
	for _, tenant := range tenants {
		if err := ctx.Err(); err != nil {
			return after, count, err
		}
		for i := 0; i < expiryPerTenant; i++ {
			done := false
			var attempt int64
			err := a.DB.InScope(ctx, db.Scope{TenantID: tenant}, func(ctx context.Context, tx *sql.Tx) error {
				var exam int64
				err := tx.QueryRowContext(ctx, `SELECT id,exam_id FROM attempts WHERE tenant_id=$1 AND status='in_progress' AND deleted_at IS NULL AND expires_at <= clock_timestamp()-interval '10 seconds' AND NOT (id = ANY($2::bigint[])) ORDER BY expires_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`, tenant, pq.Array(excluded)).Scan(&attempt, &exam)
				if errors.Is(err, sql.ErrNoRows) {
					return nil
				}
				if err != nil {
					return err
				}
				current, err := lockAttemptClock(ctx, tx, tenant, exam, attempt)
				if err != nil {
					return err
				}
				if current.Phase != "due" {
					return nil
				}
				if err = a.gradeTx(ctx, tx, &Exam{ID: exam, TenantID: tenant}, attempt); err != nil {
					return err
				}
				done = true
				return nil
			})
			if err != nil {
				a.Log.Error("Failed to finalize expired attempt", "tenant", tenant, "attempt", attempt, "err", err)
				if attempt == 0 {
					break
				}
				if len(failed) >= 2048 {
					clear(failed)
				}
				failed[attempt] = time.Now().Add(time.Minute)
				excluded = append(excluded, attempt)
				continue
			}
			if !done {
				break
			}
			count++
		}
		after = tenant
	}
	return after, count, nil
}

func (a *App) RunExpiryWorker(ctx context.Context) {
	ticker := time.NewTicker(expiryInterval)
	defer ticker.Stop()
	var cursor int64
	failed := make(map[int64]time.Time)
	for {
		next, n, err := a.expirySweepWithBackoff(ctx, cursor, failed)
		if err != nil && ctx.Err() == nil {
			a.Log.Error("Expired attempt sweep failed", "err", err)
		} else if err == nil {
			cursor = next
			if n > 0 {
				a.Log.Info("Expired attempts finalized", "count", n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
