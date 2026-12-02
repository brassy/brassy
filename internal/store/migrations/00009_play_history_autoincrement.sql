-- +goose Up
-- Play ids never come back once used, so the ListenBrainz cursor (the last play id sent) can't
-- skip a new play that reuses the id of a deleted one.
CREATE TABLE play_history_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT, track_id INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  device_id TEXT, played_at INTEGER NOT NULL
);
INSERT INTO play_history_new(id, track_id, device_id, played_at) SELECT id, track_id, device_id, played_at FROM play_history;
DROP TABLE play_history;
ALTER TABLE play_history_new RENAME TO play_history;
CREATE INDEX play_history_played ON play_history(played_at);

-- +goose Down
CREATE TABLE play_history_old (
  id INTEGER PRIMARY KEY, track_id INTEGER NOT NULL REFERENCES track(id) ON DELETE CASCADE,
  device_id TEXT, played_at INTEGER NOT NULL
);
INSERT INTO play_history_old(id, track_id, device_id, played_at) SELECT id, track_id, device_id, played_at FROM play_history;
DROP TABLE play_history;
ALTER TABLE play_history_old RENAME TO play_history;
CREATE INDEX play_history_played ON play_history(played_at);
