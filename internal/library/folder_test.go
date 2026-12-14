package library

import (
	"context"
	"slices"
	"testing"
)

// TestInFolder reads the split library one folder at a time: /a holds tracks 1 and 5,
// /b tracks 2, 3 and 4.
func TestInFolder(t *testing.T) {
	lib, _ := newSplitLibrary(t)
	ctx := context.Background()
	inA, inB := InFolder(ctx, 1), InFolder(ctx, 2)

	albums := func(ctx context.Context) []int64 {
		t.Helper()
		p, err := lib.Albums(ctx, AlbumFilter{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if p.Total != len(p.Items) {
			t.Errorf("total %d, items %d", p.Total, len(p.Items))
		}
		return albumIDs(p.Items)
	}
	if got := albums(inA); !sameIDs(got, 1, 3) {
		t.Errorf("albums in /a: %v", got)
	}
	// The split album 1 counts only its track in the folder.
	p, err := lib.Albums(inA, AlbumFilter{Limit: 10, Sort: "title"})
	if err != nil {
		t.Fatal(err)
	}
	if split := p.Items[1]; split.ID != 1 || split.TrackCount != 1 || split.DurationMS != 60000 ||
		split.DiscCount != 1 {
		t.Errorf("album 1 in /a: %+v", split)
	}
	if got := albums(inB); !sameIDs(got, 1, 2) {
		t.Errorf("albums in /b: %v", got)
	}

	artists := func(ctx context.Context) []int64 {
		t.Helper()
		p, err := lib.Artists(ctx, ArtistFilter{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, 0, len(p.Items))
		for _, a := range p.Items {
			ids = append(ids, a.ID)
		}
		return ids
	}
	if got := artists(inA); !sameIDs(got, 1, 3) {
		t.Errorf("album artists in /a: %v", got)
	}
	if got := artists(inB); !sameIDs(got, 1, 2) {
		t.Errorf("album artists in /b: %v", got)
	}

	ts, err := lib.ListTracks(inB, TrackFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 0, len(ts))
	for _, tr := range ts {
		ids = append(ids, tr.ID)
	}
	if !sameIDs(ids, 2, 3, 4) {
		t.Errorf("tracks in /b: %v", ids)
	}

	// Album 1 is split: in /a it has one track, and the starred album 2 is only in /b.
	d, err := lib.AlbumDetails(inA, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if len(d[1].Genres) != 1 || d[1].Genres[0] != "Jazz" {
		t.Errorf("album 1 genres in /a: %v", d[1].Genres)
	}
	starred, err := lib.Starred(inA)
	if err != nil {
		t.Fatal(err)
	}
	if len(starred.Albums)+len(starred.Artists)+len(starred.Tracks) != 0 {
		t.Errorf("starred in /a: %+v", starred)
	}
	if starred, err = lib.Starred(inB); err != nil || len(starred.Albums) != 1 || len(starred.Tracks) != 1 {
		t.Errorf("starred in /b: %+v, %v", starred, err)
	}

	res, err := lib.SearchWindows(inA, "", Window{Limit: 10}, Window{Limit: 10}, Window{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Artists) != 2 || len(res.Albums) != 2 || len(res.Tracks) != 2 {
		t.Errorf(
			"everything in /a: %d artists, %d albums, %d tracks",
			len(res.Artists),
			len(res.Albums),
			len(res.Tracks),
		)
	}

	// Without a folder, every switched-on folder counts.
	if got := albums(ctx); !sameIDs(got, 1, 2, 3) {
		t.Errorf("all albums: %v", got)
	}
}

func sameIDs(got []int64, want ...int64) bool {
	got = slices.Clone(got)
	slices.Sort(got)
	return slices.Equal(got, want)
}
