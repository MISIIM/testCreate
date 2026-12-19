-- Snapshot the navigation policy per attempt. Existing attempts retain the
-- historic ability to revisit questions and begin at the first question.
ALTER TABLE attempts ADD COLUMN allow_back boolean NOT NULL DEFAULT true;
ALTER TABLE attempts ADD COLUMN current_position integer NOT NULL DEFAULT 0 CHECK (current_position >= 0);
