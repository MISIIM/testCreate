package panel

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

var mediaIDPattern = regexp.MustCompile(`^[a-f0-9-]{36}$`)

// ServeQuestionImage serves an unguessable image only while it is attached to a
// live question. Authenticated panel members read within their tenant RLS scope;
// anonymous exam participants must provide an active exam join code and matching
// attempt cookie so lookups remain strictly scoped under FORCE RLS.
func (a *App) ServeQuestionImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !mediaIDPattern.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	var mime string
	u := auth.From(r.Context())
	var err error
	if u != nil {
		err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT f.mime FROM files f
				JOIN questions q ON q.image_file_id=f.id JOIN exams e ON e.id=q.exam_id
				WHERE f.id=$1 AND f.tenant_id=$2 AND q.deleted_at IS NULL AND e.deleted_at IS NULL`, id, u.TenantID).Scan(&mime)
		})
	}
	// A participant may also have a panel session in a different workspace.
	// Fall back to the separately authenticated attempt when tenant lookup fails.
	if u == nil || (err != nil && r.URL.Query().Get("code") != "") {
		code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
		if code == "" {
			http.NotFound(w, r)
			return
		}
		attCookie, cookieErr := r.Cookie("of_att_" + strings.ToLower(code))
		if cookieErr != nil || attCookie.Value == "" {
			http.NotFound(w, r)
			return
		}
		tokenHash := sha256.Sum256([]byte(attCookie.Value))
		var examID, tenantID int64
		var active bool
		err = a.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx,
				`SELECT exam_id, tenant_id, is_active FROM exam_public_index WHERE unique_code = $1`,
				code).Scan(&examID, &tenantID, &active)
		})
		if err != nil || !active {
			http.NotFound(w, r)
			return
		}
		err = a.DB.InScope(r.Context(), db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *sql.Tx) error {
			var validAttempt bool
			if e := tx.QueryRowContext(ctx,
				`SELECT EXISTS (SELECT 1 FROM attempts WHERE exam_id = $1 AND tenant_id = $2 AND session_token_hash = $3 AND deleted_at IS NULL)`,
				examID, tenantID, tokenHash[:]).Scan(&validAttempt); e != nil {
				return e
			}
			if !validAttempt {
				return sql.ErrNoRows
			}
			return tx.QueryRowContext(ctx, `SELECT f.mime FROM files f
				JOIN questions q ON q.image_file_id=f.id JOIN exams e ON e.id=q.exam_id
				WHERE f.id=$1 AND f.tenant_id=$2 AND e.id=$3 AND q.deleted_at IS NULL AND e.deleted_at IS NULL AND e.status='published'`,
				id, tenantID, examID).Scan(&mime)
		})
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(a.MediaDir, id+".img")
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, id, fileModTime(f), f)
}

func fileModTime(f *os.File) time.Time {
	if st, err := f.Stat(); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}
