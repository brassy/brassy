package library

import (
	"context"
	"errors"
	"testing"
)

func TestEditionKey(t *testing.T) {
	for in, want := range map[string]string{
		"Abbey Road":                          "abbey road",
		"Abbey Road (Remastered 2019)":        "abbey road",
		"Abbey Road - 2019 Remaster":          "abbey road",
		"Rumours (Super Deluxe)":              "rumours",
		"OK Computer [Collector's Edition]":   "ok computer",
		"Pet Sounds (Mono & Stereo) [Bonus]":  "pet sounds",
		"Nevermind (30th Anniversary)":        "nevermind",
		"Ｈｅｌｌｏ  World (Expanded Version)":     "hello world",
		"Alive (Live)":                        "alive (live)",
		"Stop Making Sense - Live":            "stop making sense - live",
		"(What's the Story) Morning Glory?":   "(what's the story) morning glory?",
		"Greatest Hits (Remastered Edition) ": "greatest hits",
	} {
		if got := EditionKey(in); got != want {
			t.Errorf("EditionKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatch(t *testing.T) {
	ctx := context.Background()
	s, db := newSplitLibrary(t)
	for _, q := range []string{
		`INSERT INTO artist(id, name, sort_name, name_key) VALUES (4, 'Various Artists', 'Various Artists', 'various artists')`,
		`INSERT INTO album(id, title, sort_title, album_artist, compilation, group_key, added_at, updated_at)
			VALUES (4, 'Hits', 'Hits', 'Various Artists', 1, 'k4', 4, 0)`,
		`INSERT INTO album_artist(album_id, artist_id, position) VALUES (4, 4, 0)`,
		`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, duration_ms,
			codec, container, mime, lossless, added_at, updated_at)
			VALUES (6, 1, '/a/Hits/1.flac', 'Hits', 100, 0, 4, 'Foxtrot', 'x', 1, 60000, 'flac', 'flac', 'audio/flac', 1, 0, 0)`,
	} {
		if _, err := db.W.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	qs := []MatchQuery{
		{Artist: "SHARED ", Album: "split"},               // exact, ignoring case and spacing
		{Artist: "Plain", Album: "Here (Deluxe Edition)"}, // only without the edition marker
		{Artist: "Plain"},                                 // artist only
		{Artist: "Plain", Album: "Split"},                 // the album is another artist's
		{Artist: "Nobody", Album: "Here"},                 // unknown artist
		{Artist: "Various Artists", Album: "Hits"},        // a compilation
		{Artist: "Hidden", Album: "Gone"},
		{Artist: ""},
	}
	want := []MatchResult{
		{ArtistID: 1, AlbumID: 1, Exact: true},
		{ArtistID: 3, AlbumID: 3},
		{ArtistID: 3},
		{ArtistID: 3},
		{},
		{ArtistID: 4, AlbumID: 4, Exact: true},
		{ArtistID: 2, AlbumID: 2, Exact: true},
		{},
	}
	check := func(want []MatchResult) {
		t.Helper()
		got, err := s.Match(ctx, qs)
		if err != nil {
			t.Fatal(err)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("Match(%+v) = %+v, want %+v", qs[i], got[i], want[i])
			}
		}
	}
	check(want)

	// A hidden music folder hides its albums and artists.
	if _, err := db.W.Exec(`UPDATE library_root SET enabled = 0 WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	want[6] = MatchResult{}
	check(want)

	if _, err := s.Match(ctx, make([]MatchQuery, MaxMatch+1)); !errors.Is(err, ErrInvalid) {
		t.Errorf("Match over the limit: err = %v, want ErrInvalid", err)
	}
}
