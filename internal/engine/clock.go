package engine

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/misiim/omegaform/internal/db"
)

const answerGrace = 10 * time.Second

// clockSnapshot uses the database clock, not the participant's device clock.
type clockSnapshot struct {
	Status      string    `json:"status"`
	Phase       string    `json:"phase"`
	ServerNow   time.Time `json:"server_now"`
	Deadline    time.Time `json:"deadline"`
	AcceptUntil time.Time `json:"accept_until"`
}

func snapshot(status string, deadline, now time.Time) clockSnapshot {
	phase := "active"
	if status != "in_progress" {
		phase = "finished"
	} else if !now.Before(deadline.Add(answerGrace)) {
		phase = "due"
	} else if !now.Before(deadline) {
		phase = "grace"
	}
	return clockSnapshot{Status: status, Phase: phase, ServerNow: now.UTC(), Deadline: deadline.UTC(), AcceptUntil: deadline.Add(answerGrace).UTC()}
}

// The lock is acquired before reading clock_timestamp. All writes and grading
// use this lock, making the deadline check and state transition atomic.
func lockAttemptClock(ctx context.Context, tx *sql.Tx, tenantID, examID, attemptID int64) (clockSnapshot, error) {
	var status string
	var deadline, now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT status,expires_at FROM attempts WHERE id=$1 AND tenant_id=$2 AND exam_id=$3 AND deleted_at IS NULL FOR UPDATE`, attemptID, tenantID, examID).Scan(&status, &deadline); err != nil {
		return clockSnapshot{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return clockSnapshot{}, err
	}
	return snapshot(status, deadline, now), nil
}

// finalize allows explicit early submission but never grades an expired attempt
// during the uniform ten-second acceptance window.
func (a *App) finalize(ctx context.Context, e *Exam, attemptID int64, manual bool) (clockSnapshot, error) {
	var current clockSnapshot
	err := a.DB.InScope(ctx, db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		current, err = lockAttemptClock(ctx, tx, e.TenantID, e.ID, attemptID)
		if err != nil {
			return err
		}
		if current.Phase == "due" || (manual && current.Phase == "active") {
			if err = a.gradeTx(ctx, tx, e, attemptID); err != nil {
				return err
			}
			var status string
			var now time.Time
			if err = tx.QueryRowContext(ctx, `SELECT status,clock_timestamp() FROM attempts WHERE id=$1`, attemptID).Scan(&status, &now); err != nil {
				return err
			}
			current = snapshot(status, current.Deadline, now)
		}
		return nil
	})
	return current, err
}

// expireLegacyAttemptCookie removes the older path-scoped cookie. Otherwise a
// browser can send it before a newer root-scoped cookie with the same name.
func (a *App) expireLegacyAttemptCookie(w http.ResponseWriter, r *http.Request, code string) {
	http.SetCookie(w, &http.Cookie{Name: attemptCookie(code), Value: "", Path: "/e/" + code, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.secure(r)})
}

// Renew already-authenticated legacy cookies too, before their old six-hour expiry.
func (a *App) refreshAttemptCookie(w http.ResponseWriter, r *http.Request, code string, deadline time.Time) {
	c, err := r.Cookie(attemptCookie(code))
	if err != nil || c.Value == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: attemptCookie(code), Value: c.Value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.secure(r), Expires: deadline.Add(24 * time.Hour)})
	a.expireLegacyAttemptCookie(w, r, code)
}

// Clock is a lightweight, no-store resynchronization endpoint.
func (a *App) Clock(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "expired"})
		return
	}
	current, err := a.finalize(r.Context(), e, att.ID, false)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "expired"})
		return
	}
	if err != nil {
		a.Log.Error("Failed to read exam clock", "err", err)
		writeJSON(w, 500, map[string]any{"error": "server"})
		return
	}
	a.refreshAttemptCookie(w, r, code, current.Deadline)
	writeJSON(w, 200, current)
}
