-- Bound tenant-scoped expiry scans without bypassing row-level security.
CREATE INDEX IF NOT EXISTS ix_attempts_tenant_expiring
    ON attempts (tenant_id, expires_at, id)
    WHERE status = 'in_progress' AND deleted_at IS NULL;
