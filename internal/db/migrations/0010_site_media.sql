-- Global media library for images uploaded from the administrator panel.
CREATE TABLE IF NOT EXISTS site_media (
    id          UUID PRIMARY KEY,
    name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 160),
    mime        TEXT NOT NULL CHECK (mime IN ('image/png', 'image/jpeg')),
    width_px    INT NOT NULL CHECK (width_px BETWEEN 1 AND 3000),
    height_px   INT NOT NULL CHECK (height_px BETWEEN 1 AND 3000),
    size_bytes  BIGINT NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 10485760),
    sha256      BYTEA NOT NULL,
    created_by  BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS ix_site_media_created_at ON site_media (created_at DESC);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON site_media TO exam_admin;
    END IF;
END $$;
