-- +goose Up
-- Artists and genres are identified by a key computed by the scanner (lowercased with
-- full Unicode case folding, NFKC, whitespace collapsed) instead of COLLATE NOCASE,
-- which only folds ASCII letters. Existing rows get lower(name) as an interim key; it
-- is unique wherever NOCASE was. Clearing the stored mtime makes the next scan re-read
-- every file, which relinks tracks to rows with scanner keys and drops the leftovers.
ALTER TABLE artist ADD COLUMN name_key TEXT NOT NULL DEFAULT '';
UPDATE artist SET name_key = lower(name);
DROP INDEX artist_identity;
CREATE UNIQUE INDEX artist_identity ON artist(name_key, IFNULL(mbid, ''));

-- genre.name keeps its UNIQUE COLLATE NOCASE column constraint, because removing it
-- would mean rebuilding a table that track_genre cascades from. Names that are equal
-- under NOCASE always have equal scanner keys, so the constraint never fires on its own.
ALTER TABLE genre ADD COLUMN name_key TEXT NOT NULL DEFAULT '';
UPDATE genre SET name_key = lower(name);
CREATE UNIQUE INDEX genre_key ON genre(name_key);

UPDATE track SET mtime = 0;

-- +goose Down
DROP INDEX genre_key;
ALTER TABLE genre DROP COLUMN name_key;
DROP INDEX artist_identity;
CREATE UNIQUE INDEX artist_identity ON artist(name COLLATE NOCASE, IFNULL(mbid, ''));
ALTER TABLE artist DROP COLUMN name_key;
