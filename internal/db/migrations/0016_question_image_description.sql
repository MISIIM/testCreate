-- NULL means an older image whose accessibility has not been reviewed.
-- An empty string means the author confirmed it is decorative or redundant.
-- Non-empty text is the author's equivalent description.
ALTER TABLE questions ADD COLUMN IF NOT EXISTS image_description TEXT;
