package panel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/misiim/omegaform/internal/db"
)

const maxImageDescriptionRunes = 5000

// A nil database value is reserved for legacy images, not an author decision.
func validateImageDescription(kind, description, body string) (string, string) {
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > maxImageDescriptionRunes {
		return "", "توضیح تصویر باید حداکثر ۵۰۰۰ نویسه باشد."
	}
	switch kind {
	case "described":
		if description == "" {
			return "", "توضیح قابل فهم تصویر را وارد کنید."
		}
		return description, ""
	case "decorative":
		if strings.TrimSpace(body) == "" {
			return "", "برای تصویر تزئینی، متن سؤال را نیز وارد کنید."
		}
		return "", ""
	default:
		return "", "مشخص کنید تصویر به توضیح نیاز دارد یا تزئینی است."
	}
}

type questionImageDescriptionData struct {
	ExamID, QuestionID                                  int64
	ExamTitle, Body, ImageURL, Kind, Description, Error string
}

// imageDescriptionForm loads and optionally updates only image accessibility metadata.
// Lock the exam on writes so a simultaneous start cannot race the attempt check.
func (a *App) imageDescriptionForm(w http.ResponseWriter, r *http.Request, save bool) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "ویرایش توضیح تصویر", u.CanOperate()) {
		return
	}
	examID, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, 404, "آزمون یافت نشد.")
		return
	}
	questionID, ok := pathID(r, "question")
	if !ok {
		a.fail(w, r, 404, "سؤال یافت نشد.")
		return
	}
	lim, err := a.LimitsOf(r.Context(), u.TenantID)
	if err != nil || !lim.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "امکان ویرایش در وضعیت فعلی حساب وجود ندارد.")
		return
	}
	if save {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "درخواست نامعتبر است.", http.StatusBadRequest)
			return
		}
	}
	data := questionImageDescriptionData{ExamID: examID, QuestionID: questionID}
	var legacy sql.NullString
	var imageID string
	var hasAttempt bool
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		query := `SELECT title FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`
		if save {
			query += ` FOR UPDATE`
		}
		if e := tx.QueryRowContext(ctx, query, examID, u.TenantID).Scan(&data.ExamTitle); e != nil {
			return e
		}
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempts WHERE exam_id=$1)`, examID).Scan(&hasAttempt); e != nil {
			return e
		}
		if hasAttempt {
			return errImageQuestionLocked
		}
		if e := tx.QueryRowContext(ctx, `SELECT body_html_clean, image_file_id::text, image_description FROM questions WHERE id=$1 AND exam_id=$2 AND image_file_id IS NOT NULL AND deleted_at IS NULL`, questionID, examID).Scan(&data.Body, &imageID, &legacy); e != nil {
			return e
		}
		data.ImageURL = "/media/" + imageID
		if !save {
			if legacy.Valid {
				if legacy.String == "" {
					data.Kind = "decorative"
				} else {
					data.Kind = "described"
					data.Description = legacy.String
				}
			}
			return nil
		}
		data.Kind = r.FormValue("image_kind")
		data.Description = r.FormValue("image_description")
		var description string
		description, data.Error = validateImageDescription(data.Kind, data.Description, data.Body)
		if data.Error != "" {
			return nil
		}
		_, e := tx.ExecContext(ctx, `UPDATE questions SET image_description=$1 WHERE id=$2 AND exam_id=$3 AND deleted_at IS NULL`, description, questionID, examID)
		return e
	})
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, 404, "سؤال یافت نشد.")
		return
	}
	if errors.Is(err, errImageQuestionLocked) {
		a.fail(w, r, http.StatusConflict, "با شروع اولین تلاش، ویرایش سؤال‌ها قفل می‌شود.")
		return
	}
	if err != nil {
		a.Log.Error("Failed to update question image description", "err", err)
		a.fail(w, r, 500, "خواندن یا ذخیره توضیح تصویر ناموفق بود.")
		return
	}
	if save && data.Error == "" {
		a.logAudit(r.Context(), u, "exam.question.image_description.update", "question", questionID)
		http.Redirect(w, r, fmt.Sprintf("/app/exams/%d#question-%s", examID, strconv.FormatInt(questionID, 10)), http.StatusSeeOther)
		return
	}
	a.render(w, r, "panel", "question_image_description", "توضیح تصویر سؤال — OmegaForm", "توضیح تصویر سؤال", data)
}

var errImageQuestionLocked = errors.New("question is locked after an attempt")

func (a *App) QuestionImageDescriptionForm(w http.ResponseWriter, r *http.Request) {
	a.imageDescriptionForm(w, r, false)
}
func (a *App) UpdateQuestionImageDescription(w http.ResponseWriter, r *http.Request) {
	a.imageDescriptionForm(w, r, true)
}
