-- +goose Up
-- Stars and ratings for albums and artists, as track_stats holds them for tracks.
-- Album play counts are not stored; they are summed from track_stats.
CREATE TABLE album_stats (
  album_id INTEGER PRIMARY KEY REFERENCES album(id) ON DELETE CASCADE,
  starred_at INTEGER, rating INTEGER
);
CREATE TABLE artist_stats (
  artist_id INTEGER PRIMARY KEY REFERENCES artist(id) ON DELETE CASCADE,
  starred_at INTEGER, rating INTEGER
);

-- +goose Down
DROP TABLE artist_stats;
DROP TABLE album_stats;
