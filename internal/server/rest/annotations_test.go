package rest

import (
	"testing"
)

func TestStarsAndRatings(t *testing.T) { forAuthModes(t, testStarsAndRatings) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testStarsAndRatings(t *testing.T, s *testServer) {
	s.do(t, "PUT", "/albums/1/star", nil, 204)
	s.do(t, "PUT", "/albums/1/star", nil, 204) // starring again is fine
	s.do(t, "PUT", "/tracks/12/star", nil, 204)
	s.do(t, "PUT", "/artists/1/star", nil, 204)
	s.do(t, "PUT", "/albums/99/star", nil, 404)
	s.do(t, "PUT", "/tracks/abc/star", nil, 400)

	album := s.do(t, "GET", "/albums/1", nil, 200)
	if album["starredAt"] == nil {
		t.Errorf("album not starred: %v", album)
	}
	tracks := album["discs"].([]any)[0].(map[string]any)["tracks"].([]any)
	if tracks[0].(map[string]any)["starredAt"] != nil || tracks[1].(map[string]any)["starredAt"] == nil {
		t.Errorf("track stars: %v", tracks)
	}
	if a := s.do(t, "GET", "/artists/1", nil, 200); a["starredAt"] == nil {
		t.Errorf("artist not starred: %v", a)
	}
	st := s.do(t, "GET", "/starred", nil, 200)
	if len(st["albums"].([]any)) != 1 || len(st["tracks"].([]any)) != 1 || len(st["artists"].([]any)) != 1 {
		t.Errorf("starred: %v", st)
	}

	s.do(t, "DELETE", "/albums/1/star", nil, 204)
	if album := s.do(t, "GET", "/albums/1", nil, 200); album["starredAt"] != nil {
		t.Errorf("album still starred: %v", album["starredAt"])
	}

	s.do(t, "PUT", "/albums/2/rating", map[string]any{"rating": 4}, 204)
	s.do(t, "PUT", "/tracks/21/rating", map[string]any{"rating": 5}, 204)
	if album := s.do(t, "GET", "/albums/2", nil, 200); album["rating"] != 4.0 {
		t.Errorf("album rating: %v", album["rating"])
	}
	if tr := s.do(t, "GET", "/tracks/21", nil, 200); tr["rating"] != 5.0 {
		t.Errorf("track rating: %v", tr["rating"])
	}
	s.do(t, "PUT", "/tracks/21/rating", map[string]any{"rating": 0}, 204)
	if tr := s.do(t, "GET", "/tracks/21", nil, 200); tr["rating"] != nil {
		t.Errorf("rating not cleared: %v", tr["rating"])
	}
	s.do(t, "PUT", "/tracks/21/rating", map[string]any{"rating": 6}, 400)
	s.do(t, "PUT", "/tracks/21/rating", map[string]any{}, 400)
	s.do(t, "PUT", "/tracks/99/rating", map[string]any{"rating": 3}, 404)
	s.do(t, "PUT", "/artists/1/rating", map[string]any{"rating": 3}, 204)
	if a := s.do(t, "GET", "/artists/1", nil, 200); a["rating"] != 3.0 {
		t.Errorf("artist rating: %v", a["rating"])
	}
}

func TestHistoryAndMostPlayed(t *testing.T) { forAuthModes(t, testHistoryAndMostPlayed) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testHistoryAndMostPlayed(t *testing.T, s *testServer) {
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO device(id, name, driver, last_seen) VALUES ('upnp:x', 'Living Room', 'upnp', 0)`)
	plays := []struct {
		track int
		at    int
	}{{21, 100}, {21, 200}, {22, 300}, {11, 400}, {21, 500}}
	for _, p := range plays {
		exec(`INSERT INTO play_history(track_id, device_id, played_at) VALUES (?, 'upnp:x', ?)`, p.track, p.at)
		exec(`INSERT INTO track_stats(track_id, play_count, last_played) VALUES (?, 1, ?)
			ON CONFLICT(track_id) DO UPDATE SET play_count = play_count + 1, last_played = excluded.last_played`, p.track, p.at)
	}

	top := s.do(t, "GET", "/most-played/tracks?limit=2", nil, 200)["items"].([]any)
	if len(top) != 2 || top[0].(map[string]any)["id"] != 21.0 || top[0].(map[string]any)["playCount"] != 3.0 {
		t.Errorf("most played tracks: %v", top)
	}
	albums := s.do(t, "GET", "/most-played/albums", nil, 200)["items"].([]any)
	if len(albums) != 2 || albums[0].(map[string]any)["id"] != 2.0 {
		t.Errorf("most played albums: %v", albums)
	}

	page := s.do(t, "GET", "/history?limit=2", nil, 200)
	items := page["items"].([]any)
	first := items[0].(map[string]any)
	if len(items) != 2 || page["total"] != 5.0 || page["next"] == nil || first["playedAt"] != 500.0 ||
		first["device"] != "Living Room" || first["track"].(map[string]any)["id"] != 21.0 {
		t.Fatalf("history: %v", page)
	}
	rest := s.do(t, "GET", "/history?limit=10&cursor="+page["next"].(string), nil, 200)
	if len(rest["items"].([]any)) != 3 || rest["next"] != nil {
		t.Errorf("history page 2: %v", rest)
	}
	s.do(t, "GET", "/history?cursor=bogus", nil, 400)
}
