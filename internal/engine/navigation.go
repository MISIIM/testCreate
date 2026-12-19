package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/misiim/omegaform/internal/db"
)

var errNavigationConflict = errors.New("exam navigation conflict")

type advanceInput struct {
	answerIn
	Position int `json:"position"`
}

// Advance commits the visible answer and the forward-only cursor under the
// same attempt lock. Retrying the exact same request is safe after a lost reply.
func (a *App) Advance(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	e, att, err := a.currentAttempt(r, code)
	if err != nil {
		writeJSON(w, 401, map[string]any{"error": "expired"})
		return
	}
	var in advanceInput
	if err = json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil || in.Seq < 1 || in.Position < 0 || in.Position >= len(att.Order)-1 || att.Order[in.Position] != in.QuestionID {
		writeJSON(w, 400, map[string]any{"error": "invalid_navigation"})
		return
	}
	sel, _ := json.Marshal(normalizeSel(in.Options))
	var position int
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: e.TenantID}, func(ctx context.Context, tx *sql.Tx) error {
		clock, err := lockAttemptClock(ctx, tx, e.TenantID, e.ID, att.ID)
		if err != nil {
			return err
		}
		if clock.Phase == "finished" {
			return errAttemptClosed
		}
		if clock.Phase != "active" {
			return errAttemptExpired
		}
		var allow bool
		if err = tx.QueryRowContext(ctx, `SELECT allow_back,current_position FROM attempts WHERE id=$1`, att.ID).Scan(&allow, &position); err != nil {
			return err
		}
		if allow {
			return errNavigationConflict
		}
		if position == in.Position+1 {
			var same bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempt_answers WHERE exam_id=$1 AND attempt_id=$2 AND question_id=$3 AND client_seq=$4 AND selected_options=$5::jsonb AND COALESCE(descriptive_text,'')=$6)`, e.ID, att.ID, in.QuestionID, in.Seq, string(sel), in.Text).Scan(&same)
			if err != nil {
				return err
			}
			if !same {
				return errNavigationConflict
			}
			return nil
		}
		if position != in.Position {
			return errNavigationConflict
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO attempt_answers(exam_id,attempt_id,tenant_id,question_id,selected_options,descriptive_text,client_seq,updated_at)
   VALUES($1,$2,$3,$4,$5::jsonb,$6,$7,now()) ON CONFLICT(exam_id,attempt_id,question_id) DO UPDATE SET selected_options=EXCLUDED.selected_options,descriptive_text=EXCLUDED.descriptive_text,client_seq=EXCLUDED.client_seq,updated_at=now() WHERE attempt_answers.client_seq < EXCLUDED.client_seq`, e.ID, att.ID, e.TenantID, in.QuestionID, string(sel), in.Text, in.Seq)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			var same bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempt_answers WHERE exam_id=$1 AND attempt_id=$2 AND question_id=$3 AND client_seq=$4 AND selected_options=$5::jsonb AND COALESCE(descriptive_text,'')=$6)`, e.ID, att.ID, in.QuestionID, in.Seq, string(sel), in.Text).Scan(&same)
			if err != nil {
				return err
			}
			if !same {
				return errNavigationConflict
			}
		}
		position++
		_, err = tx.ExecContext(ctx, `UPDATE attempts SET current_position=$1,updated_at=now() WHERE id=$2`, position, att.ID)
		return err
	})
	switch {
	case errors.Is(err, errNavigationConflict):
		writeJSON(w, 409, map[string]any{"error": "navigation_conflict"})
	case errors.Is(err, errAttemptClosed):
		writeJSON(w, 409, map[string]any{"error": "closed"})
	case errors.Is(err, errAttemptExpired):
		writeJSON(w, 409, map[string]any{"error": "expired"})
	case err != nil:
		a.Log.Error("Failed to advance exam", "err", err)
		writeJSON(w, 500, map[string]any{"error": "server"})
	default:
		writeJSON(w, 200, map[string]any{"ok": true, "position": position})
	}
}
