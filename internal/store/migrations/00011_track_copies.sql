-- +goose Up
-- A copy is a track an album also has in a better format (docs/DATA_MODEL.md, "Copies in other
-- formats"): copy_level is 1 when the better one is in another music folder, 2 when it is in the
-- same one. The scanner sets it; library_refresh makes it do so for tracks already stored.
ALTER TABLE track ADD COLUMN copy_level INTEGER NOT NULL DEFAULT 0;
CREATE VIEW listed_track AS SELECT * FROM visible_track WHERE copy_level = 0;
INSERT INTO kv(key, value) SELECT 'library_refresh', '1' WHERE EXISTS (SELECT 1 FROM track)
  ON CONFLICT(key) DO UPDATE SET value = excluded.value;

-- +goose Down
DELETE FROM kv WHERE key = 'library_refresh';
DROP VIEW listed_track;
ALTER TABLE track DROP COLUMN copy_level;
