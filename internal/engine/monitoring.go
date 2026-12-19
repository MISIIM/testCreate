package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/misiim/omegaform/internal/db"
)

// Historical exams and attempts keep the existing count-only behavior.
func monitorSettings(raw []byte) (string, int) {
	var value struct {
		Mode  string `json:"monitor_mode"`
		Limit *int   `json:"monitor_limit"`
	}
	_ = json.Unmarshal(raw, &value)
	mode := "count"
	if value.Mode == "off" || value.Mode == "terminate" {
		mode = value.Mode
	}
	limit := 3
	if value.Limit != nil && *value.Limit >= 0 && *value.Limit <= 100 {
		limit = *value.Limit
	}
	return mode, limit
}

var monitorEventID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

// Event reports browser observations, not proof of cheating. Under the same
// row lock used by answers and grading, deduplicate delivery and atomically
// apply the configured action. Unconfirmed client-side answers are not graded.
func (a *App) Event(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		writeJSON(w, 401, map[string]any{"error": "expired"})
		return
	}
	var in struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in) != nil {
		writeJSON(w, 400, map[string]any{"error": "bad_json"})
		return
	}
	switch in.Type {
	case "tab_hidden", "tab_visible", "reconnect", "fullscreen_exit", "paste":
	default:
		writeJSON(w, 400, map[string]any{"error": "bad_type"})
		return
	}
	if in.ID != "" && !monitorEventID.MatchString(in.ID) {
		writeJSON(w, 400, map[string]any{"error": "bad_event_id"})
		return
	}
	var count, limit int
	var mode, reason string
	var status string
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		clock, err := lockAttemptClock(ctx, tx, e.TenantID, e.ID, att.ID)
		if err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, `SELECT tab_switch_count,monitor_mode,monitor_limit,COALESCE(termination_reason,''),status FROM attempts WHERE id=$1`, att.ID).Scan(&count, &mode, &limit, &reason, &status); err != nil {
			return err
		}
		if clock.Phase != "active" {
			return nil
		}
		if mode == "off" && (in.Type == "tab_hidden" || in.Type == "tab_visible") {
			return nil
		}
		// IDs are mandatory in termination mode; legacy clients remain compatible
		// in the pre-existing count-only mode but cannot trigger a termination.
		if in.Type == "tab_hidden" && mode == "terminate" && in.ID == "" {
			return errMonitorIDRequired
		}
		var eventID any
		if in.ID != "" {
			eventID = in.ID
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO attempt_events(tenant_id,exam_id,attempt_id,type,client_event_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT (attempt_id,client_event_id) WHERE client_event_id IS NOT NULL DO NOTHING`, e.TenantID, e.ID, att.ID, in.Type, eventID)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if in.Type == "tab_hidden" && inserted == 1 {
			count++
			if _, err = tx.ExecContext(ctx, `UPDATE attempts SET tab_switch_count=$1 WHERE id=$2`, count, att.ID); err != nil {
				return err
			}
			if mode == "terminate" && count > limit {
				if _, err = tx.ExecContext(ctx, `UPDATE attempts SET termination_reason='exit_limit' WHERE id=$1`, att.ID); err != nil {
					return err
				}
				if err = a.gradeTx(ctx, tx, e, att.ID); err != nil {
					return err
				}
				reason = "exit_limit"
				if err = tx.QueryRowContext(ctx, `SELECT status FROM attempts WHERE id=$1`, att.ID).Scan(&status); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if errors.Is(err, errMonitorIDRequired) {
		writeJSON(w, 400, map[string]any{"error": "event_id_required"})
		return
	}
	if err != nil {
		a.Log.Error("Failed to record exam event", "err", err)
		writeJSON(w, 500, map[string]any{"error": "server"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "count": count, "mode": mode, "limit": limit, "terminated": reason == "exit_limit", "status": status})
}

var errMonitorIDRequired = errors.New("event id required")
