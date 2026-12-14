-- Reusable participant groups. Existing exam rosters and attempts are untouched.
CREATE TABLE participant_profiles (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    full_name TEXT NOT NULL,
    mobile TEXT NOT NULL,
    identifier TEXT,
    password_hash TEXT,
    needs_review BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, mobile),
    UNIQUE (id, tenant_id)
);
CREATE TABLE participant_groups (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    legacy_exam_id BIGINT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (id, tenant_id),
    UNIQUE (tenant_id, legacy_exam_id),
    FOREIGN KEY (legacy_exam_id, tenant_id) REFERENCES exams(id, tenant_id) ON DELETE CASCADE
);
CREATE TABLE participant_group_members (
    tenant_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    participant_id BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, participant_id),
    FOREIGN KEY (group_id, tenant_id) REFERENCES participant_groups(id, tenant_id) ON DELETE CASCADE,
    FOREIGN KEY (participant_id, tenant_id) REFERENCES participant_profiles(id, tenant_id) ON DELETE CASCADE
);
CREATE TABLE exam_participant_groups (
    tenant_id BIGINT NOT NULL,
    exam_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (exam_id, group_id),
    FOREIGN KEY (exam_id, tenant_id) REFERENCES exams(id, tenant_id) ON DELETE CASCADE,
    FOREIGN KEY (group_id, tenant_id) REFERENCES participant_groups(id, tenant_id) ON DELETE CASCADE
);
CREATE TABLE participant_group_migrations (
    tenant_id BIGINT PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    completed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE exam_roster ADD COLUMN group_participant_id BIGINT;
ALTER TABLE exam_roster ADD COLUMN legacy_credential BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE exam_roster ADD CONSTRAINT exam_roster_group_participant_fk
    FOREIGN KEY (group_participant_id, tenant_id) REFERENCES participant_profiles(id, tenant_id) ON DELETE RESTRICT;
CREATE INDEX ix_group_members_participant ON participant_group_members(tenant_id, participant_id);
CREATE INDEX ix_exam_groups_group ON exam_participant_groups(tenant_id, group_id);
CREATE INDEX ix_roster_group_participant ON exam_roster(tenant_id, group_participant_id);

DO $$
DECLARE t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY['participant_profiles','participant_groups','participant_group_members','exam_participant_groups','participant_group_migrations'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_tenant()) WITH CHECK (tenant_id = current_tenant())',t);
    END LOOP;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_app') THEN
        GRANT SELECT,INSERT,UPDATE,DELETE ON participant_profiles,participant_groups,participant_group_members,exam_participant_groups,participant_group_migrations TO exam_app;
        GRANT USAGE,SELECT ON SEQUENCE participant_profiles_id_seq,participant_groups_id_seq TO exam_app;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='exam_admin') THEN
        GRANT SELECT,INSERT,UPDATE,DELETE ON participant_profiles,participant_groups,participant_group_members,exam_participant_groups,participant_group_migrations TO exam_admin;
        GRANT USAGE,SELECT ON SEQUENCE participant_profiles_id_seq,participant_groups_id_seq TO exam_admin;
    END IF;
END $$;
