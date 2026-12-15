package upnpcd

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/brassy/brassy/internal/player/upnp"
)

// seedSearch adds the library from seed to the full-text index, as a scan would.
func seedSearch(t *testing.T, e *env) {
	t.Helper()
	seed(t, e)
	for _, q := range []string{
		`INSERT INTO track_fts(rowid, title, artist, album) SELECT t.id, t.title, t.artist, a.title
			FROM track t JOIN album a ON a.id = t.album_id`,
		`INSERT INTO album_fts(rowid, title, album_artist) SELECT id, title, album_artist FROM album`,
		`INSERT INTO artist_fts(rowid, name) SELECT id, name FROM artist`,
	} {
		if _, err := e.db.W.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) search(t *testing.T, container, criteria string, start, count int) (browseResult, error) {
	t.Helper()
	out, err := e.call(t, cds, "Search",
		upnp.Arg{Name: "ContainerID", Value: container}, upnp.Arg{Name: "SearchCriteria", Value: criteria},
		upnp.Arg{Name: "Filter", Value: "*"}, upnp.Arg{Name: "StartingIndex", Value: fmt.Sprint(start)},
		upnp.Arg{Name: "RequestedCount", Value: fmt.Sprint(count)}, upnp.Arg{Name: "SortCriteria", Value: ""})
	if err != nil {
		return browseResult{}, err
	}
	return parseResult(t, out), nil
}

func TestSearch(t *testing.T) {
	e := newEnv(t)
	seedSearch(t, e)
	for _, c := range []struct{ criteria, want string }{
		{`dc:title contains "song"`, "t:2"},
		// BubbleUPnP-style track search.
		{`upnp:class derivedfrom "object.item.audioItem" and (dc:title contains "intro" or upnp:artist contains "intro")`, "t:1"},
		{`upnp:class = "object.container.album.musicAlbum" and dc:title contains "live"`, "al:1"},
		{`upnp:class derivedfrom "object.container.person" and dc:title contains "solo"`, "ar:2"},
		{`upnp:artist contains "band"`, "ar:1 al:1 t:1 t:2 t:3"},
		{`upnp:album contains "second" and upnp:class derivedfrom "object.item"`, "t:3"},
		{`dc:title contains "song" and dc:title doesNotContain "son"`, ""},
		{`dc:title = "SONG"`, "t:2"},
		{`dc:title contains "intro" or dc:title contains "opus"`, "t:1 t:3"},
		{`upnp:class derivedfrom "object.container.album"`, ""}, // no value to look up
		{`*`, ""},
	} {
		r, err := e.search(t, "0", c.criteria, 0, 0)
		if err != nil {
			t.Errorf("%s: %v", c.criteria, err)
			continue
		}
		// Matches come in relevance order within each type; compare them as sets.
		if got := sortedIDs(r.doc.ids()); got != sortedIDs(c.want) {
			t.Errorf("%s = %q, want %q", c.criteria, got, c.want)
		}
	}
	all, err := e.search(t, "0", `upnp:artist contains "band"`, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.search(t, "0", `upnp:artist contains "band"`, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Join(
		strings.Fields(all.doc.ids())[1:3],
		" ",
	); r.doc.ids() != want || r.returned != "2" ||
		r.total != "5" {
		t.Errorf("paged search = %q (returned %s, total %s), want %q", r.doc.ids(), r.returned, r.total, want)
	}
	for _, bad := range []string{
		`dc:title contains`, `dc:title contains song`, `(dc:title contains "a"`,
		`dc:title exists "true"`, `dc:title like "a"`, `"a" contains "b"`, `dc:title contains "a" and`,
	} {
		if _, err := e.search(t, "0", bad, 0, 0); !upnp.IsUPnPError(err, 708) {
			t.Errorf("%s: error %v, want 708", bad, err)
		}
	}
	if _, err := e.search(t, "nope", `dc:title contains "a"`, 0, 0); !upnp.IsUPnPError(err, 710) {
		t.Errorf("unknown container: error %v, want 710", err)
	}
	out, err := e.call(t, cds, "GetSearchCapabilities")
	if err != nil || out["SearchCaps"] != searchCaps {
		t.Errorf("GetSearchCapabilities = %v, %v", out, err)
	}
}

func TestParseCriteria(t *testing.T) {
	c, err := parseCriteria(`a = "1" or b = "2" and c exists false`)
	if err != nil {
		t.Fatal(err)
	}
	// "and" binds tighter than "or".
	if c.op != "or" || c.right.op != "and" || c.right.right.op != "exists" || c.right.right.value != "false" {
		t.Errorf("parsed %+v", c)
	}
	c, err = parseCriteria(`dc:title contains "say \"hi\" \\ bye"`)
	if err != nil || c.value != `say "hi" \ bye` {
		t.Errorf("escaped value = %q, %v", c.value, err)
	}
}

func TestFold(t *testing.T) {
	for in, want := range map[string]string{"Pięknoręki": "piekno", "CAFÉ": "cafe"} {
		if got := fold(in); len(got) < len(want) || got[:len(want)] != want {
			t.Errorf("fold(%q) = %q, want prefix %q", in, got, want)
		}
	}
}

func sortedIDs(ids string) string {
	f := strings.Fields(ids)
	sort.Strings(f)
	return strings.Join(f, " ")
}
