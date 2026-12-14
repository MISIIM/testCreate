-- Keep results paging and per-exam aggregates scoped to active attempts.
-- Both orderings include the unique id for stable page boundaries.
CREATE INDEX IF NOT EXISTS ix_attempts_results_created
    ON attempts (tenant_id, exam_id, created_at, id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS ix_attempts_results_name
    ON attempts (tenant_id, exam_id,
        lower(translate(participant_name, '۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩يك', '01234567890123456789یک')), id)
    WHERE deleted_at IS NULL;
