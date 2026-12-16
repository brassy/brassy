package upnpcd

import (
	"encoding/xml"
	"fmt"
	"strings"
	"testing"

	"github.com/brassy/brassy/internal/player/upnp"
)

// seed fills the library: two albums by two album artists, a guest artist on one
// track, two genres, two decades and a folder tree.
func seed(t *testing.T, e *env) {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.db.W.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, '/music', 'Music')`)
	exec(`INSERT INTO artwork(id, hash, source, mime) VALUES (5, 'h', 'folder', 'image/jpeg')`)
	exec(`INSERT INTO artist(id, name, sort_name, name_key) VALUES
		(1, 'The Band', 'Band, The', 'the band'), (2, 'Solo & Co', 'Solo & Co', 'solo & co'), (3, 'Guest', 'Guest', 'guest')`)
	exec(
		`INSERT INTO album(id, title, sort_title, album_artist, year, group_key, track_count, artwork_id, added_at, updated_at)
		VALUES (1, 'Live <One>', 'Live <One>', 'The Band', 1994, 'a', 2, 5, 10, 0),
		       (2, 'Second', 'Second', 'Solo & Co', 2003, 'b', 1, NULL, 20, 0)`,
	)
	exec(`INSERT INTO album_artist(album_id, artist_id, position) VALUES (1, 1, 0), (2, 2, 0)`)
	tracks := []struct {
		id, album        int
		dir, title, mime string
	}{
		{1, 1, "Band/Live", "Intro", "audio/flac"},
		{2, 1, "Band/Live", "Song", "audio/flac"},
		{3, 2, "Solo", "Opus", "audio/ogg; codecs=opus"},
	}
	for _, tr := range tracks {
		exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, duration_ms,
			codec, container, mime, sample_rate, bit_depth, channels, bitrate, lossless, added_at, updated_at)
			VALUES (?, 1, ?, ?, 1000, 0, ?, ?, 'The Band', ?, 185500, 'flac', 'flac', ?, 96000, 24, 2, 2000, 1, 0, 0)`,
			tr.id, fmt.Sprintf("/music/%s/%d.flac", tr.dir, tr.id), tr.dir, tr.album, tr.title, tr.id, tr.mime)
	}
	exec(`INSERT INTO track_artist(track_id, artist_id, role, position) VALUES
		(1, 1, 'artist', 0), (2, 1, 'artist', 0), (2, 3, 'artist', 1), (3, 2, 'artist', 0)`)
	exec(`INSERT INTO genre(id, name, name_key) VALUES (1, 'Rock', 'rock'), (2, 'Jazz', 'jazz')`)
	exec(`INSERT INTO track_genre(track_id, genre_id) VALUES (1, 1), (2, 1), (3, 2)`)
}

// didlDoc is a parsed Browse result.
type didlDoc struct {
	Containers []didlObject `xml:"container"`
	Items      []didlObject `xml:"item"`
}

type didlObject struct {
	ID         string `xml:"id,attr"`
	ParentID   string `xml:"parentID,attr"`
	RefID      string `xml:"refID,attr"`
	ChildCount string `xml:"childCount,attr"`
	Title      string `xml:"title"`
	Class      string `xml:"class"`
	AlbumArt   string `xml:"albumArtURI"`
	Res        struct {
		ProtocolInfo string `xml:"protocolInfo,attr"`
		Duration     string `xml:"duration,attr"`
		URL          string `xml:",chardata"`
	} `xml:"res"`
}

func (d didlDoc) ids() string {
	ids := make([]string, 0, len(d.Containers)+len(d.Items))
	for _, o := range append(append([]didlObject{}, d.Containers...), d.Items...) {
		ids = append(ids, o.ID)
	}
	return strings.Join(ids, " ")
}

type browseResult struct {
	doc      didlDoc
	returned string
	total    string
}

func (e *env) browse(t *testing.T, id, flag string, start, count int) (browseResult, error) {
	t.Helper()
	out, err := e.call(t, cds, "Browse",
		upnp.Arg{Name: "ObjectID", Value: id}, upnp.Arg{Name: "BrowseFlag", Value: flag},
		upnp.Arg{Name: "Filter", Value: "*"}, upnp.Arg{Name: "StartingIndex", Value: fmt.Sprint(start)},
		upnp.Arg{Name: "RequestedCount", Value: fmt.Sprint(count)}, upnp.Arg{Name: "SortCriteria", Value: ""})
	if err != nil {
		return browseResult{}, err
	}
	return parseResult(t, out), nil
}

// parseResult reads a Browse or Search response.
func parseResult(t *testing.T, out map[string]string) browseResult {
	t.Helper()
	var doc didlDoc
	if err := xml.Unmarshal([]byte(out["Result"]), &doc); err != nil {
		t.Fatalf("result is not valid DIDL-Lite: %v\n%s", err, out["Result"])
	}
	return browseResult{doc: doc, returned: out["NumberReturned"], total: out["TotalMatches"]}
}

func (e *env) children(t *testing.T, id string) didlDoc {
	t.Helper()
	r, err := e.browse(t, id, "BrowseDirectChildren", 0, 0)
	if err != nil {
		t.Fatalf("children of %s: %v", id, err)
	}
	return r.doc
}

func TestBrowseTree(t *testing.T) {
	e := newEnv(t)
	seed(t, e)
	for _, c := range []struct{ id, want string }{
		{"0", "albums recent artists albumartists genres decades folders playlists played"},
		{"albums", "al:1 al:2"},
		{"recent", "al:2 al:1"},
		{"played", ""},
		{"artists", "ar:1 ar:3 ar:2"}, // by sort name: "Band, The", "Guest", "Solo & Co"
		{"albumartists", "aa:1 aa:2"},
		{"ar:3", "al:1"},
		{"aa:1", "al:1"},
		{"genres", "g:2 g:1"},
		{"g:1", "al:1"},
		{"decades", "d:2000 d:1990"},
		{"d:1990", "al:1"},
		{"folders", "f:1"},
		{"f:1", "f:1/Band f:1/Solo"},
		{"f:1/Band/Live", "t:1 t:2"},
		{"al:1", "t:1 t:2"},
		{"t:1", ""},
	} {
		if got := e.children(t, c.id).ids(); got != c.want {
			t.Errorf("children of %s = %q, want %q", c.id, got, c.want)
		}
	}
}

func TestBrowseMetadata(t *testing.T) {
	e := newEnv(t)
	seed(t, e)
	for _, c := range []struct{ id, parent, title, class, childCount string }{
		{"0", "-1", "Test Server", classContainer, "9"},
		{"genres", "0", "Genres", classContainer, ""},
		{"al:1", "albums", "Live <One>", classAlbum, "2"},
		{"aa:2", "albumartists", "Solo & Co", classArtist, "1"},
		{"ar:3", "artists", "Guest", classArtist, ""},
		{"g:2", "genres", "Jazz", classGenre, "1"},
		{"d:2000", "decades", "2000s", classFolder, "1"},
		{"f:1/Band/Live", "f:1/Band", "Live", classFolder, ""},
		{"f:1", "folders", "Music", classFolder, ""},
		{"t:2", "al:1", "Song", classTrack, ""},
	} {
		r, err := e.browse(t, c.id, "BrowseMetadata", 0, 0)
		if err != nil {
			t.Errorf("metadata of %s: %v", c.id, err)
			continue
		}
		objs := append(append([]didlObject{}, r.doc.Containers...), r.doc.Items...)
		if len(objs) != 1 || r.returned != "1" || r.total != "1" {
			t.Errorf("metadata of %s: %d objects, returned %s, total %s", c.id, len(objs), r.returned, r.total)
			continue
		}
		o := objs[0]
		if o.ID != c.id || o.ParentID != c.parent || o.Title != c.title || o.Class != c.class ||
			o.ChildCount != c.childCount {
			t.Errorf("metadata of %s = %+v, want parent %q title %q class %q childCount %q",
				c.id, o, c.parent, c.title, c.class, c.childCount)
		}
	}
	for _, id := range []string{"al:999", "al:x", "t:0", "nope", "d:1950", "f:9", "aa:"} {
		if _, err := e.browse(t, id, "BrowseMetadata", 0, 0); !upnp.IsUPnPError(err, 701) {
			t.Errorf("metadata of %s: error %v, want 701", id, err)
		}
		if _, err := e.browse(t, id, "BrowseDirectChildren", 0, 0); !upnp.IsUPnPError(err, 701) {
			t.Errorf("children of %s: error %v, want 701", id, err)
		}
	}
}

func TestBrowseTrackResource(t *testing.T) {
	e := newEnv(t)
	seed(t, e)
	doc := e.children(t, "g:2")
	if doc.ids() != "al:2" {
		t.Fatalf("g:2 = %q", doc.ids())
	}
	tracks := e.children(t, "al:2").Items
	if len(tracks) != 1 {
		t.Fatalf("al:2 tracks = %+v", tracks)
	}
	tr := tracks[0]
	if !strings.HasPrefix(tr.Res.URL, "http://127.0.0.1:") || !strings.HasSuffix(tr.Res.URL, "/stream/3") {
		t.Errorf("stream URL = %q, want the address the client connected to", tr.Res.URL)
	}
	if !strings.HasPrefix(tr.Res.ProtocolInfo, "http-get:*:audio/ogg:DLNA.ORG_OP=01") {
		t.Errorf("protocolInfo = %q, want the MIME type without parameters", tr.Res.ProtocolInfo)
	}
	if tr.Res.Duration != "0:03:05.500" {
		t.Errorf("duration = %q", tr.Res.Duration)
	}
	album := e.children(t, "albums").Containers[0]
	if !strings.HasSuffix(album.AlbumArt, "/art/5?size=600&v=h") {
		t.Errorf("album art = %q", album.AlbumArt)
	}
}

func TestBrowsePaging(t *testing.T) {
	e := newEnv(t)
	seed(t, e)
	for _, c := range []struct {
		id           string
		start, count int
		want         string
	}{
		{"0", 2, 3, "artists albumartists genres"},
		{"0", 7, 5, "playlists played"},
		{"0", 9, 5, ""},
		{"albums", 1, 1, "al:2"},
		{"artists", 1, 1, "ar:3"},
		{"al:1", 1, 0, "t:2"},
	} {
		r, err := e.browse(t, c.id, "BrowseDirectChildren", c.start, c.count)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.doc.ids(); got != c.want || r.returned != fmt.Sprint(len(strings.Fields(c.want))) {
			t.Errorf("%s from %d, %d: %q (returned %s), want %q", c.id, c.start, c.count, got, r.returned, c.want)
		}
	}
	r, _ := e.browse(t, "albums", "BrowseDirectChildren", 1, 1)
	if r.total != "2" {
		t.Errorf("albums total = %s, want 2", r.total)
	}
}

func TestBrowsePlaylists(t *testing.T) {
	e := newEnv(t)
	seed(t, e)
	if _, err := e.db.W.Exec(
		`INSERT INTO playlist(id, name, created_at, updated_at) VALUES (1, 'Mix', 0, 0), (2, 'Empty', 0, 0)`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(
		`INSERT INTO playlist_item(playlist_id, position, track_id) VALUES (1, 0, 3), (1, 1, 1), (1, 2, 3)`,
	); err != nil {
		t.Fatal(err)
	}
	if got := e.children(t, "playlists").ids(); got != "pl:2 pl:1" {
		t.Errorf("playlists = %q, want them by name", got)
	}
	doc := e.children(t, "pl:1")
	if got := doc.ids(); got != "pl:1/0 pl:1/1 pl:1/2" {
		t.Fatalf("entries = %q", got)
	}
	// The same track twice: distinct entries, each referring to the track.
	for i, want := range []string{"t:3", "t:1", "t:3"} {
		it := doc.Items[i]
		if it.RefID != want || it.ParentID != "pl:1" || it.Class != classTrack ||
			!strings.HasSuffix(it.Res.URL, "/stream/"+want[2:]) {
			t.Errorf("entry %d = %+v, want a reference to %s", i, it, want)
		}
	}
	r, err := e.browse(t, "pl:1/2", "BrowseMetadata", 0, 0)
	if err != nil || r.doc.ids() != "pl:1/2" || r.doc.Items[0].RefID != "t:3" {
		t.Errorf("entry metadata = %+v, %v", r.doc, err)
	}
	r, err = e.browse(t, "pl:1", "BrowseMetadata", 0, 0)
	if c := r.doc.Containers; err != nil || len(c) != 1 || c[0].Class != classPlaylist || c[0].ChildCount != "3" ||
		c[0].ParentID != "playlists" {
		t.Errorf("playlist metadata = %+v, %v", r.doc, err)
	}
	for _, id := range []string{"pl:9", "pl:x", "pl:1/3", "pl:1/01", "pl:1/-1", "pl:"} {
		if _, err := e.browse(t, id, "BrowseMetadata", 0, 0); !upnp.IsUPnPError(err, 701) {
			t.Errorf("metadata of %s: %v, want 701", id, err)
		}
	}
}

// The albums of a switched-off music folder are left out of every container.
func TestBrowseHidesSwitchedOffFolder(t *testing.T) {
	e := newEnv(t)
	seed(t, e)
	for _, q := range []string{
		`INSERT INTO library_root(id, path, name, enabled) VALUES (2, '/path/to/off', 'Off', 0)`,
		`UPDATE track SET root_id = 2 WHERE album_id = 2`,
	} {
		if _, err := e.db.W.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ id, want string }{
		{"albums", "al:1"},
		{"recent", "al:1"},
		{"artists", "ar:1 ar:3"},
		{"albumartists", "aa:1"},
		{"genres", "g:1"},
		{"decades", "d:1990"},
		{"folders", "f:1"},
		{"f:1", "f:1/Band"},
	} {
		if got := e.children(t, c.id).ids(); got != c.want {
			t.Errorf("children of %s = %q, want %q", c.id, got, c.want)
		}
	}
	if _, err := e.browse(t, "al:2", "BrowseMetadata", 0, 0); err == nil {
		t.Error("hidden album al:2 has metadata")
	}
}
