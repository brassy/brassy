-- +goose Up
-- Whether the session was playing when it was last saved, so that after a restart a
-- player still reporting playback is continued only if it really was playing.
ALTER TABLE session ADD COLUMN playing INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE session DROP COLUMN playing;
