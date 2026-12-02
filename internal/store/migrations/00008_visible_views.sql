-- +goose Up
-- What clients see (docs/DATA_MODEL.md, "Visible rows"): the tracks of enabled music folders,
-- and the albums and artists that have at least one of them. Every read in internal/library
-- goes through these views; the scanner writes and collects garbage on the base tables.
CREATE VIEW visible_track AS
  SELECT t.* FROM track t JOIN library_root r ON r.id = t.root_id WHERE r.enabled = 1;
CREATE VIEW visible_album AS
  SELECT a.* FROM album a WHERE EXISTS (SELECT 1 FROM visible_track t WHERE t.album_id = a.id);
CREATE VIEW visible_artist AS
  SELECT ar.* FROM artist ar
  WHERE EXISTS (SELECT 1 FROM track_artist ta JOIN visible_track t ON t.id = ta.track_id WHERE ta.artist_id = ar.id)
     OR EXISTS (SELECT 1 FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id WHERE aa.artist_id = ar.id);

-- +goose Down
DROP VIEW visible_artist;
DROP VIEW visible_album;
DROP VIEW visible_track;
