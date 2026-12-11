package panel

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

var mediaIDPattern = regexp.MustCompile(`^[a-f0-9-]{36}$`)

// ServeQuestionImage serves an unguessable image only while it is attached to a
// live question. Public exam images are available to test takers; draft images
// are visible only to an authenticated member of their tenant.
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
	} else {
		err = a.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT f.mime FROM files f
				JOIN questions q ON q.image_file_id=f.id JOIN exams e ON e.id=q.exam_id
				WHERE f.id=$1 AND q.deleted_at IS NULL AND e.deleted_at IS NULL AND e.status='published'`, id).Scan(&mime)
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
