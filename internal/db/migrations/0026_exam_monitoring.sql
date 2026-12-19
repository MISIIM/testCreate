-- Snapshot settings for each attempt: old attempts retain their count-only behavior.
ALTER TABLE attempts ADD COLUMN monitor_mode text NOT NULL DEFAULT 'count' CHECK (monitor_mode IN ('off','count','terminate'));
ALTER TABLE attempts ADD COLUMN monitor_limit integer NOT NULL DEFAULT 3 CHECK (monitor_limit BETWEEN 0 AND 100);
ALTER TABLE attempts ADD COLUMN termination_reason text CHECK (termination_reason IS NULL OR termination_reason = 'exit_limit');
ALTER TABLE attempt_events ADD COLUMN client_event_id text CHECK (client_event_id IS NULL OR length(client_event_id) BETWEEN 1 AND 80);
CREATE UNIQUE INDEX ix_attempt_event_client_id ON attempt_events (attempt_id, client_event_id) WHERE client_event_id IS NOT NULL;
CREATE INDEX ix_attempts_exam_ip_started ON attempts (tenant_id, exam_id, ip, started_at) WHERE ip IS NOT NULL AND deleted_at IS NULL;
