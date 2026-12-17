-- Evaluation surveys extend ordinary surveys without changing existing responses.
ALTER TABLE surveys
  ADD COLUMN item_label text NOT NULL DEFAULT '',
  ADD COLUMN items jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(items) = 'array'),
  ADD COLUMN item_selection_limit integer NOT NULL DEFAULT 30 CHECK (item_selection_limit BETWEEN 1 AND 30),
  ADD COLUMN allow_repeat boolean NOT NULL DEFAULT false;

ALTER TABLE survey_questions
  ADD COLUMN per_item boolean NOT NULL DEFAULT false;
ALTER TABLE survey_questions DROP CONSTRAINT survey_questions_type_check;
ALTER TABLE survey_questions ADD CONSTRAINT survey_questions_type_check
  CHECK (type IN ('single_choice','multi_choice','short_text','long_text','scale'));

ALTER TABLE survey_responses
  ADD COLUMN item_answers jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(item_answers) = 'object');
ALTER TABLE surveys ADD COLUMN structure_version bigint NOT NULL DEFAULT 1 CHECK (structure_version > 0);
