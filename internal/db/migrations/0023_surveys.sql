-- Surveys are independent of exams and their scoring or participant data.
-- Separate plan quotas are conservative defaults; administrators can adjust
-- them per plan. They do not consume exam quotas.
ALTER TABLE plans ADD COLUMN survey_max_active integer NOT NULL DEFAULT 50 CHECK (survey_max_active >= 0);
ALTER TABLE plans ADD COLUMN survey_max_responses integer NOT NULL DEFAULT 10000 CHECK (survey_max_responses >= 0);

CREATE TABLE surveys (
  id bigserial PRIMARY KEY,
  tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  code text NOT NULL UNIQUE,
  title text NOT NULL,
  description text NOT NULL DEFAULT '',
  identified boolean NOT NULL DEFAULT false,
  starts_at timestamptz,
  ends_at timestamptz,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'closed')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(id, tenant_id),
  CHECK (ends_at IS NULL OR starts_at IS NULL OR ends_at > starts_at)
);
CREATE INDEX surveys_tenant_created ON surveys(tenant_id, id DESC);

-- Only an opaque capability-to-scope mapping is visible without a tenant.
CREATE TABLE survey_public_index (
  code text PRIMARY KEY,
  survey_id bigint NOT NULL,
  tenant_id bigint NOT NULL,
  FOREIGN KEY (survey_id, tenant_id) REFERENCES surveys(id, tenant_id) ON DELETE CASCADE
);
CREATE TABLE survey_questions (
  id bigserial PRIMARY KEY,
  tenant_id bigint NOT NULL,
  survey_id bigint NOT NULL,
  body text NOT NULL,
  type text NOT NULL CHECK (type IN ('single_choice','multi_choice','short_text','long_text')),
  required boolean NOT NULL DEFAULT false,
  options jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(options) = 'array'),
  sort_order integer NOT NULL,
  FOREIGN KEY (survey_id, tenant_id) REFERENCES surveys(id, tenant_id) ON DELETE CASCADE
);
CREATE INDEX survey_questions_order ON survey_questions(tenant_id, survey_id, sort_order, id);
CREATE TABLE survey_responses (
  id bigserial PRIMARY KEY,
  tenant_id bigint NOT NULL,
  survey_id bigint NOT NULL,
  respondent_name text NOT NULL DEFAULT '',
  respondent_mobile text NOT NULL DEFAULT '',
  answers jsonb NOT NULL CHECK (jsonb_typeof(answers) = 'object'),
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (survey_id, tenant_id) REFERENCES surveys(id, tenant_id) ON DELETE CASCADE
);
CREATE INDEX survey_responses_list ON survey_responses(tenant_id, survey_id, id DESC);
-- Browser-repeat markers are separate from responses and are not identity proof.
CREATE TABLE survey_browser_markers (
  tenant_id bigint NOT NULL,
  survey_id bigint NOT NULL,
  marker bytea NOT NULL,
  PRIMARY KEY (survey_id, marker),
  FOREIGN KEY (survey_id, tenant_id) REFERENCES surveys(id, tenant_id) ON DELETE CASCADE
);
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['surveys','survey_questions','survey_responses','survey_browser_markers'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_tenant()) WITH CHECK (tenant_id = current_tenant())', t);
  END LOOP;
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
    GRANT SELECT,INSERT,UPDATE,DELETE ON surveys,survey_questions,survey_responses,survey_browser_markers,survey_public_index TO exam_app;
    GRANT USAGE,SELECT ON SEQUENCE surveys_id_seq,survey_questions_id_seq,survey_responses_id_seq TO exam_app;
  END IF;
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
    GRANT SELECT,INSERT,UPDATE,DELETE ON surveys,survey_questions,survey_responses,survey_browser_markers,survey_public_index TO exam_admin;
    GRANT USAGE,SELECT ON SEQUENCE surveys_id_seq,survey_questions_id_seq,survey_responses_id_seq TO exam_admin;
  END IF;
END $$;
