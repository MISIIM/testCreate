package panel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/db"
)

type essayGradeItem struct {
	QuestionID  int64
	Order       int
	Body        string
	MaxScore    float64
	MaxScoreStr string
	AnswerText  string
	ManualScore string
	Comment     string
	Graded      bool
}

type attemptGradeData struct {
	Exam      ExamRow
	AttemptID int64
	Name      string
	Status    string
	Total     string
	Items     []essayGradeItem
	Error     string
	Success   string
}

func parseGradeScore(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	s = strings.NewReplacer(
		"۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4",
		"۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9",
		"٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4",
		"٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9",
		"٫", ".", "/", ".", ",", ".",
	).Replace(s)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func (a *App) loadAttemptGradeData(ctx context.Context, tenantID, userID, examID, attemptID int64) (attemptGradeData, error) {
	d := attemptGradeData{AttemptID: attemptID}
	err := a.DB.InScope(ctx, db.Scope{TenantID: tenantID, UserID: userID}, func(ctx context.Context, tx *sql.Tx) error {
		if e := tx.QueryRowContext(ctx,
			`SELECT id, title, unique_code, status FROM exams
			  WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`,
			examID, tenantID).Scan(&d.Exam.ID, &d.Exam.Title, &d.Exam.Code, &d.Exam.Status); e != nil {
			return e
		}
		var total sql.NullFloat64
		if e := tx.QueryRowContext(ctx,
			`SELECT participant_name, status, score FROM attempts
			  WHERE id = $1 AND exam_id = $2 AND tenant_id = $3 AND deleted_at IS NULL`,
			attemptID, examID, tenantID).Scan(&d.Name, &d.Status, &total); e != nil {
			return e
		}
		if total.Valid {
			d.Total = strconv.FormatFloat(total.Float64, 'f', 2, 64)
		}
		rows, e := tx.QueryContext(ctx, `
			SELECT q.id, q.sort_order, q.body_html_clean, q.score,
			       COALESCE(aa.descriptive_text, ''), aa.manual_score, COALESCE(aa.manual_comment, '')
			  FROM questions q
			  LEFT JOIN attempt_answers aa
			    ON aa.exam_id = q.exam_id AND aa.attempt_id = $2 AND aa.question_id = q.id AND aa.tenant_id = $3
			 WHERE q.exam_id = $1 AND q.type = 'descriptive' AND q.deleted_at IS NULL
			 ORDER BY q.sort_order, q.id`, examID, attemptID, tenantID)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var it essayGradeItem
			var ms sql.NullFloat64
			if e := rows.Scan(&it.QuestionID, &it.Order, &it.Body, &it.MaxScore, &it.AnswerText, &ms, &it.Comment); e != nil {
				return e
			}
			it.MaxScoreStr = strconv.FormatFloat(it.MaxScore, 'f', 2, 64)
			if ms.Valid {
				it.Graded = true
				it.ManualScore = strconv.FormatFloat(ms.Float64, 'f', 2, 64)
			}
			d.Items = append(d.Items, it)
		}
		return rows.Err()
	})
	return d, err
}

// AttemptGradeForm renders the manual essay grading screen for one attempt.
func (a *App) AttemptGradeForm(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !u.CanOperate() {
		a.fail(w, r, http.StatusForbidden, "دسترسی برای تصحیح دستی ندارید.")
		return
	}
	examID, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "آزمون یافت نشد.")
		return
	}
	attemptID, ok := pathID(r, "attempt")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "پاسخ‌نامه یافت نشد.")
		return
	}
	d, err := a.loadAttemptGradeData(r.Context(), u.TenantID, u.ID, examID, attemptID)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, http.StatusNotFound, "پاسخ‌نامه یافت نشد.")
		return
	}
	if err != nil {
		a.Log.Error("Failed to load attempt for manual grading", "err", err)
		a.fail(w, r, http.StatusInternalServerError, "خواندن پاسخ‌نامه ناموفق بود.")
		return
	}
	if r.URL.Query().Get("ok") == "saved" {
		d.Success = "نمرات تشریحی ذخیره و نمره کل به‌روزرسانی شد."
	}
	a.render(w, r, "panel", "attempt_grade", "تصحیح دستی — "+d.Name,
		"ثبت نمره سؤالات تشریحی و بازمحاسبه نمره کل.", d)
}

// GradeAttempt validates manual essay scores, saves them under RLS, and
// atomically recalculates the attempt total score and grading status.
func (a *App) GradeAttempt(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !u.CanOperate() {
		a.fail(w, r, http.StatusForbidden, "دسترسی برای تصحیح دستی ندارید.")
		return
	}
	limits, err := a.LimitsOf(r.Context(), u.TenantID)
	if err != nil || !limits.CanWrite() {
		a.fail(w, r, http.StatusForbidden, "این فضای کاری در حال حاضر اجازه تغییر ندارد.")
		return
	}
	examID, ok := pathID(r, "id")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "آزمون یافت نشد.")
		return
	}
	attemptID, ok := pathID(r, "attempt")
	if !ok {
		a.fail(w, r, http.StatusNotFound, "پاسخ‌نامه یافت نشد.")
		return
	}
	if err := r.ParseForm(); err != nil {
		a.fail(w, r, http.StatusBadRequest, "داده‌های فرم نامعتبر است.")
		return
	}

	var validationErr string
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		var status string
		if e := tx.QueryRowContext(ctx,
			`SELECT status FROM attempts
			  WHERE id = $1 AND exam_id = $2 AND tenant_id = $3 AND deleted_at IS NULL FOR UPDATE`,
			attemptID, examID, u.TenantID).Scan(&status); e != nil {
			return e
		}
		// A merely submitted attempt may not have objective scores calculated yet.
		// Do not replace those missing scores with zero or mark it fully graded.
		if status != "pending_manual" && status != "graded" && status != "auto_graded" {
			validationErr = "این پاسخ‌نامه هنوز آمادهٔ تصحیح دستی نیست یا باطل شده است."
			return errors.New("attempt not gradable")
		}

		type qMeta struct {
			ID       int64
			MaxScore float64
		}
		qrows, e := tx.QueryContext(ctx,
			`SELECT id, score FROM questions
			  WHERE exam_id = $1 AND type = 'descriptive' AND deleted_at IS NULL ORDER BY sort_order, id`,
			examID)
		if e != nil {
			return e
		}
		var qs []qMeta
		for qrows.Next() {
			var q qMeta
			if e := qrows.Scan(&q.ID, &q.MaxScore); e != nil {
				qrows.Close()
				return e
			}
			qs = append(qs, q)
		}
		if e := qrows.Err(); e != nil {
			qrows.Close()
			return e
		}
		qrows.Close()

		for _, q := range qs {
			rawScore := strings.TrimSpace(r.FormValue(fmt.Sprintf("score_%d", q.ID)))
			comment := strings.TrimSpace(r.FormValue(fmt.Sprintf("comment_%d", q.ID)))
			if len([]rune(comment)) > 1000 {
				validationErr = "توضیح مصحح بیش از حد طولانی است (حداکثر ۱۰۰۰ نویسه)."
				return errors.New("comment too long")
			}
			if rawScore == "" {
				continue
			}
			val, valid := parseGradeScore(rawScore)
			if !valid || val < 0 || val > q.MaxScore {
				validationErr = fmt.Sprintf("نمره واردشده برای سؤال باید عددی بین ۰ و %.2f باشد.", q.MaxScore)
				return errors.New("invalid score")
			}
			val = math.Round(val*100) / 100
			if _, e := tx.ExecContext(ctx, `
				INSERT INTO attempt_answers (exam_id, attempt_id, tenant_id, question_id,
				                             selected_options, earned_score, manual_score, manual_comment,
				                             graded_by, graded_at, updated_at)
				VALUES ($1, $2, $3, $4, '[]'::jsonb, $5, $5, NULLIF($6, ''), $7, now(), now())
				ON CONFLICT (exam_id, attempt_id, question_id) DO UPDATE
				   SET manual_score   = EXCLUDED.manual_score,
				       earned_score   = EXCLUDED.earned_score,
				       manual_comment = EXCLUDED.manual_comment,
				       graded_by      = EXCLUDED.graded_by,
				       graded_at      = now(),
				       updated_at     = now()`,
				examID, attemptID, u.TenantID, q.ID, val, comment, u.ID); e != nil {
				return e
			}
		}

		// Recalculate total score preserving objective earned_score values
		// (including negative and partial marking already applied by gradeTx).
		var total float64
		if e := tx.QueryRowContext(ctx, `
			SELECT GREATEST(0, COALESCE(SUM(aa.earned_score), 0))
			  FROM attempt_answers aa
			  JOIN questions q ON q.id = aa.question_id AND q.exam_id = aa.exam_id
			 WHERE aa.exam_id = $1 AND aa.attempt_id = $2 AND aa.tenant_id = $3 AND q.deleted_at IS NULL`,
			examID, attemptID, u.TenantID).Scan(&total); e != nil {
			return e
		}
		total = math.Round(total*100) / 100

		var pendingCount int
		if e := tx.QueryRowContext(ctx, `
			SELECT count(*)
			  FROM questions q
			  JOIN attempt_answers aa
			    ON aa.exam_id = q.exam_id AND aa.attempt_id = $2 AND aa.question_id = q.id AND aa.tenant_id = $3
			 WHERE q.exam_id = $1 AND q.type = 'descriptive' AND q.deleted_at IS NULL
			   AND btrim(COALESCE(aa.descriptive_text, '')) <> ''
			   AND aa.manual_score IS NULL`,
			examID, attemptID, u.TenantID).Scan(&pendingCount); e != nil {
			return e
		}

		newStatus := "graded"
		if pendingCount > 0 {
			newStatus = "pending_manual"
		}
		_, e = tx.ExecContext(ctx, `
			UPDATE attempts
			   SET status = $2,
			       score = $3,
			       graded_at = CASE WHEN $2 = 'graded' THEN now() ELSE graded_at END,
			       updated_at = now()
			 WHERE id = $1 AND exam_id = $4 AND tenant_id = $5`,
			attemptID, newStatus, total, examID, u.TenantID)
		return e
	})

	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, http.StatusNotFound, "پاسخ‌نامه یافت نشد.")
		return
	}
	if validationErr != "" {
		d, loadErr := a.loadAttemptGradeData(r.Context(), u.TenantID, u.ID, examID, attemptID)
		if loadErr != nil {
			a.fail(w, r, http.StatusBadRequest, validationErr)
			return
		}
		d.Error = validationErr
		for i := range d.Items {
			id := d.Items[i].QuestionID
			if v, ok := r.PostForm[fmt.Sprintf("score_%d", id)]; ok && len(v) > 0 {
				d.Items[i].ManualScore = v[0]
			}
			if v, ok := r.PostForm[fmt.Sprintf("comment_%d", id)]; ok && len(v) > 0 {
				d.Items[i].Comment = v[0]
			}
		}
		// WriteHeader sends headers immediately; these must be set first.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusBadRequest)
		a.render(w, r, "panel", "attempt_grade", "تصحیح دستی — "+d.Name,
			"ثبت نمره سؤالات تشریحی و بازمحاسبه نمره کل.", d)
		return
	}
	if err != nil {
		a.Log.Error("Failed to save manual grades", "err", err)
		a.fail(w, r, http.StatusInternalServerError, "ذخیره نمرات تشریحی ناموفق بود.")
		return
	}
	a.logAudit(r.Context(), u, "attempt.grade", "attempt", attemptID)
	http.Redirect(w, r, fmt.Sprintf("/app/exams/%d/attempts/%d/grade?ok=saved", examID, attemptID), http.StatusSeeOther)
}
