package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/db"
)

var errQuestionStarted = errors.New("question editing locked after an attempt")
var errQuestionStale = errors.New("question was edited by another user")
var errQuestionUnsupported = errors.New("question options cannot be safely edited")

type editQuestionOption struct {
	Index   int
	Text    string
	Correct bool
}
type editQuestionData struct {
	ExamID, QuestionID                               int64
	ExamTitle, Type, Body, Score, Revision, ImageURL string
	Options                                          []editQuestionOption
	Errors                                           Errors
}

// editQuestion serializes with Start through the exam row. A participant can
// never start between checking for attempts and updating the question/key.
func (a *App) editQuestion(w http.ResponseWriter, r *http.Request, save bool) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !a.requireRole(w, r, "ویرایش سؤال", u.CanOperate()) {
		return
	}
	lim, err := a.LimitsOf(r.Context(), u.TenantID)
	if err != nil || !lim.CanWrite() {
		a.fail(w, r, 403, "امکان ویرایش در وضعیت فعلی حساب وجود ندارد.")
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
	if save {
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "درخواست نامعتبر یا بیش از حد بزرگ است.", http.StatusBadRequest)
			return
		}
	}
	d := editQuestionData{ExamID: examID, QuestionID: questionID}
	for i := 0; i < 6; i++ {
		d.Options = append(d.Options, editQuestionOption{Index: i})
	}
	var saved bool
	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		query := `SELECT title FROM exams WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`
		if save {
			query += ` FOR UPDATE`
		}
		if e := tx.QueryRowContext(ctx, query, examID, u.TenantID).Scan(&d.ExamTitle); e != nil {
			return e
		}
		var started bool
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempts WHERE exam_id=$1)`, examID).Scan(&started); e != nil {
			return e
		}
		if started {
			return errQuestionStarted
		}
		var optionsJSON, keyJSON []byte
		var image sql.NullString
		var imageDescription sql.NullString
		var revision string
		if e := tx.QueryRowContext(ctx, `SELECT type,body_html_clean,score::text,options,answer_key,image_file_id::text,image_description,xmin::text FROM questions WHERE id=$1 AND exam_id=$2 AND deleted_at IS NULL`, questionID, examID).Scan(&d.Type, &d.Body, &d.Score, &optionsJSON, &keyJSON, &image, &imageDescription, &revision); e != nil {
			return e
		}
		if image.Valid {
			d.ImageURL = "/media/" + image.String
		}
		var opts []map[string]json.RawMessage
		var keys map[string]map[string]json.RawMessage
		if json.Unmarshal(optionsJSON, &opts) != nil || len(opts) > len(d.Options) || json.Unmarshal(keyJSON, &keys) != nil {
			return errQuestionUnsupported
		}
		if keys == nil {
			keys = map[string]map[string]json.RawMessage{}
		}
		ids := make([]string, len(opts))
		used := map[string]bool{}
		for i, opt := range opts {
			var text, id string
			if json.Unmarshal(opt["id"], &id) != nil || id == "" || used[id] || json.Unmarshal(opt["text"], &text) != nil || strings.TrimSpace(text) == "" {
				return errQuestionUnsupported
			}
			ids[i], used[id] = id, true
			d.Options[i].Text = text
			if key := keys[id]; key != nil {
				_ = json.Unmarshal(key["correct"], &d.Options[i].Correct)
			}
		}
		d.Revision = revision
		if !save {
			return nil
		}
		if r.FormValue("revision") != revision {
			return errQuestionStale
		}
		d.Type, d.Body, d.Score = r.FormValue("type"), strings.TrimSpace(r.FormValue("body")), strings.TrimSpace(r.FormValue("score"))
		if d.Type != "single_choice" && d.Type != "multi_choice" && d.Type != "descriptive" {
			d.Errors.Add("type", "نوع سؤال معتبر نیست.")
		}
		if d.Body == "" && (!image.Valid || (imageDescription.Valid && imageDescription.String == "")) {
			d.Errors.Add("body", "متن سؤال را وارد کنید؛ تصویر تزئینی جایگزین متن نیست.")
		}
		score, e := strconv.ParseFloat(strings.ReplaceAll(d.Score, "٫", "."), 64)
		if e != nil || math.IsNaN(score) || math.IsInf(score, 0) || score < .25 || score > 100 {
			d.Errors.Add("score", "بارم باید بین ۰٫۲۵ تا ۱۰۰ باشد.")
		}
		texts := r.Form["opt_text"]
		if len(texts) != len(d.Options) {
			d.Errors.Add("options", "تعداد گزینه‌های فرم معتبر نیست.")
		}
		selected := map[string]bool{}
		for _, v := range r.Form["opt_correct"] {
			selected[v] = true
		}
		for i := range d.Options {
			d.Options[i].Text = ""
			if i < len(texts) {
				d.Options[i].Text = strings.TrimSpace(texts[i])
			}
			d.Options[i].Correct = selected[strconv.Itoa(i)]
		}
		newOpts := make([]map[string]json.RawMessage, 0, len(d.Options))
		newKeys := map[string]map[string]json.RawMessage{}
		correct := 0
		if d.Type != "descriptive" {
			for i, option := range d.Options {
				if option.Text == "" {
					continue
				}
				var id string
				var item map[string]json.RawMessage
				if i < len(opts) {
					id, item = ids[i], opts[i]
				} else {
					for n := 1; ; n++ {
						id = fmt.Sprintf("option-%d", n)
						if !used[id] {
							used[id] = true
							break
						}
					}
					item = map[string]json.RawMessage{}
				}
				idBytes, _ := json.Marshal(id)
				textBytes, _ := json.Marshal(option.Text)
				item["id"], item["text"] = idBytes, textBytes
				key := keys[id]
				if key == nil {
					key = map[string]json.RawMessage{"weight": json.RawMessage("1")}
				}
				key["correct"], _ = json.Marshal(option.Correct)
				if option.Correct {
					correct++
				}
				newOpts = append(newOpts, item)
				newKeys[id] = key
			}
			if len(newOpts) < 2 {
				d.Errors.Add("options", "حداقل دو گزینه لازم است.")
			}
			if correct == 0 {
				d.Errors.Add("options", "حداقل یک پاسخ درست انتخاب کنید.")
			} else if d.Type == "single_choice" && correct != 1 {
				d.Errors.Add("options", "سؤال تک‌گزینه‌ای باید یک پاسخ درست داشته باشد.")
			}
		}
		if !d.Errors.Empty() {
			return nil
		}
		encodedOpts, e := json.Marshal(newOpts)
		if e != nil {
			return e
		}
		encodedKeys, e := json.Marshal(newKeys)
		if e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, `UPDATE questions SET type=$1,body_html=$2,body_html_clean=$2,score=$3,options=$4::jsonb,answer_key=$5::jsonb WHERE id=$6 AND exam_id=$7 AND deleted_at IS NULL`, d.Type, d.Body, score, string(encodedOpts), string(encodedKeys), questionID, examID)
		if e == nil {
			saved = true
		}
		return e
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.fail(w, r, 404, "سؤال یا آزمون یافت نشد.")
		return
	case errors.Is(err, errQuestionStarted):
		a.fail(w, r, 409, "با شروع اولین تلاش، ویرایش سؤال‌ها برای حفظ نتایج قفل می‌شود.")
		return
	case errors.Is(err, errQuestionStale):
		a.fail(w, r, 409, "این سؤال هم‌زمان تغییر کرده است؛ صفحه را دوباره باز کنید.")
		return
	case errors.Is(err, errQuestionUnsupported):
		a.fail(w, r, 409, "ساختار این سؤال در ویرایشگر فعلی پشتیبانی نمی‌شود؛ اطلاعات آن تغییر نکرد.")
		return
	case err != nil:
		a.Log.Error("Failed to edit exam question", "err", err)
		a.fail(w, r, 500, "خواندن یا ذخیره سؤال ناموفق بود.")
		return
	}
	if saved {
		a.logAudit(r.Context(), u, "exam.question.update", "question", questionID)
		http.Redirect(w, r, fmt.Sprintf("/app/exams/%d?question=updated#question-%d", examID, questionID), http.StatusSeeOther)
		return
	}
	a.render(w, r, "panel", "question_edit", "ویرایش سؤال — OmegaForm", "ویرایش سؤال آزمون", d)
}

func (a *App) EditQuestionForm(w http.ResponseWriter, r *http.Request) { a.editQuestion(w, r, false) }
func (a *App) UpdateQuestion(w http.ResponseWriter, r *http.Request)   { a.editQuestion(w, r, true) }
