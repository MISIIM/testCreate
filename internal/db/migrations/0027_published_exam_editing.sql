-- Serialize content edits with exam starts. Once any attempt exists, including
-- a soft-deleted one, its question content and grading key must not change.
CREATE OR REPLACE FUNCTION assert_exam_editable() RETURNS trigger AS $$
DECLARE has_attempt BOOLEAN;
BEGIN
    PERFORM 1 FROM exams WHERE id = COALESCE(NEW.exam_id, OLD.exam_id) FOR UPDATE;
    SELECT EXISTS (SELECT 1 FROM attempts WHERE exam_id = COALESCE(NEW.exam_id, OLD.exam_id)) INTO has_attempt;
    IF has_attempt THEN
        RAISE EXCEPTION 'EXAM_LOCKED: question content cannot change after an attempt starts'
              USING ERRCODE = '23514';
    END IF;
    RETURN COALESCE(NEW, OLD);
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER trg_questions_lock ON questions;
CREATE TRIGGER trg_questions_lock
    BEFORE UPDATE OF options, answer_key, score, type, negative_ratio, body_html,
                     body_html_clean, image_file_id, image_description, deleted_at ON questions
    FOR EACH ROW EXECUTE FUNCTION assert_exam_editable();
