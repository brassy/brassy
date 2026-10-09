-- +goose Up
-- A session keeps its stream token across restarts, so a renderer that is still playing
-- one of its stream URLs is recognized and followed instead of being treated as foreign.
-- stream_seq is the last sequence number used in those URLs.
ALTER TABLE session ADD COLUMN stream_token TEXT NOT NULL DEFAULT '';
ALTER TABLE session ADD COLUMN stream_seq INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE session DROP COLUMN stream_seq;
ALTER TABLE session DROP COLUMN stream_token;
