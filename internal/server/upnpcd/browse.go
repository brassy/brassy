package upnpcd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/brassy/brassy/internal/artwork"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/stream"
)

// The browse tree (PROTOCOLS.md, section 1b). Object IDs are stable: fixed names for
// the top-level containers, and a prefix plus a library ID below them. An album or
// track can be reached along several paths, but always has the same ID and parent.
const (
	idRoot         = "0"
	idAlbums       = "albums"
	idRecent       = "recent"
	idArtists      = "artists"
	idAlbumArtists = "albumartists"
	idGenres       = "genres"
	idDecades      = "decades"
	idFolders      = "folders"
	idPlaylists    = "playlists"
	idPlayed       = "played"

	prefixAlbum       = "al:"
	prefixArtist      = "ar:" // a track artist: every album they appear on
	prefixAlbumArtist = "aa:" // an album artist: their own albums
	prefixGenre       = "g:"
	prefixDecade      = "d:"
	prefixFolder      = "f:"
	prefixTrack       = "t:"
	prefixPlaylist    = "pl:" // a playlist; its entries are pl:<id>/<position>
)

// shortListSize caps the "recently" lists.
const shortListSize = 100

var errBadID = errors.New("malformed object ID")

type topLevel struct{ id, title string }

var topLevels = []topLevel{
	{idAlbums, "Albums"},
	{idRecent, "Recently Added"},
	{idArtists, "Artists"},
	{idAlbumArtists, "Album Artists"},
	{idGenres, "Genres"},
	{idDecades, "Decades"},
	{idFolders, "Folders"},
	{idPlaylists, "Playlists"},
	{idPlayed, "Recently Played"},
}

func parseID(id, prefix string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(id, prefix), 10, 64)
	if err != nil || n <= 0 {
		return 0, errBadID
	}
	return n, nil
}

// metadata returns the object itself (BrowseMetadata).
//
//nolint:gocognit,funlen // a dispatch with one branch per command or object kind; split up it reads worse
func (s *Server) metadata(ctx context.Context, id string) (object, error) {
	lib := s.o.Library
	switch {
	case id == idRoot:
		return object{
			id: idRoot, parentID: "-1", title: s.o.Name, class: classContainer, container: true,
			childCount: len(topLevels),
		}, nil
	case strings.HasPrefix(id, prefixAlbum):
		n, err := parseID(id, prefixAlbum)
		if err != nil {
			return object{}, err
		}
		a, err := lib.Album(ctx, n)
		if err != nil {
			return object{}, err
		}
		return s.albumObject(ctx, a.AlbumSummary), nil
	case strings.HasPrefix(id, prefixArtist), strings.HasPrefix(id, prefixAlbumArtist):
		prefix, parent := prefixArtist, idArtists
		if strings.HasPrefix(id, prefixAlbumArtist) {
			prefix, parent = prefixAlbumArtist, idAlbumArtists
		}
		n, err := parseID(id, prefix)
		if err != nil {
			return object{}, err
		}
		a, err := lib.Artist(ctx, n)
		if err != nil {
			return object{}, err
		}
		o := s.artistObject(ctx, a.ArtistSummary, prefix, parent)
		if prefix == prefixAlbumArtist {
			o.childCount = len(a.Albums) + len(a.Compilations)
		}
		return o, nil
	case strings.HasPrefix(id, prefixGenre):
		n, err := parseID(id, prefixGenre)
		if err != nil {
			return object{}, err
		}
		g, err := lib.Genre(ctx, n)
		if err != nil {
			return object{}, err
		}
		return genreObject(*g), nil
	case strings.HasPrefix(id, prefixDecade):
		year, err := parseID(id, prefixDecade)
		if err != nil {
			return object{}, err
		}
		page, err := lib.Albums(ctx, library.AlbumFilter{Decade: int(year), Limit: 1})
		if err != nil {
			return object{}, err
		}
		if page.Total == 0 {
			return object{}, library.ErrNotFound
		}
		return decadeObject(library.Decade{Year: int(year), AlbumCount: page.Total}), nil
	case strings.HasPrefix(id, prefixFolder):
		f, err := lib.Folder(ctx, strings.TrimPrefix(id, prefixFolder))
		if err != nil {
			return object{}, err
		}
		parent := idFolders
		if f.Parent != nil && *f.Parent != "" {
			parent = prefixFolder + *f.Parent
		}
		return folderObject(f.Name, f.Path, parent), nil
	case strings.HasPrefix(id, prefixTrack):
		n, err := parseID(id, prefixTrack)
		if err != nil {
			return object{}, err
		}
		t, err := lib.Track(ctx, n)
		if err != nil {
			return object{}, err
		}
		return s.trackObject(ctx, *t, ""), nil
	case strings.HasPrefix(id, prefixPlaylist):
		plID, pos, entry, err := parsePlaylistID(id)
		if err != nil {
			return object{}, err
		}
		if !entry {
			p, err := lib.Playlist(ctx, plID)
			if err != nil {
				return object{}, err
			}
			return s.playlistObject(ctx, p.PlaylistSummary), nil
		}
		ts, err := lib.PlaylistTracks(ctx, plID)
		if err != nil {
			return object{}, err
		}
		if pos >= len(ts) {
			return object{}, library.ErrNotFound
		}
		return s.playlistEntry(ctx, plID, pos, ts[pos]), nil
	}
	for _, t := range topLevels {
		if t.id == id {
			return object{
				id: t.id, parentID: idRoot, title: t.title, class: classContainer, container: true,
				childCount: -1,
			}, nil
		}
	}
	return object{}, errBadID
}

// children returns a page of the object's children (BrowseDirectChildren) and
// how many there are in all.
//
//nolint:gocognit,funlen // a dispatch with one branch per command or object kind; split up it reads worse
func (s *Server) children(ctx context.Context, req browseRequest) ([]object, int, error) {
	lib := s.o.Library
	id := req.objectID
	albums := func(f library.AlbumFilter) ([]object, int, error) {
		f.Cursor, f.Limit = library.EncodeCursor(req.start), req.limit()
		page, err := lib.Albums(ctx, f)
		if err != nil {
			return nil, 0, err
		}
		return s.albumObjects(ctx, page.Items), page.Total, nil
	}
	switch {
	case id == idRoot:
		objs := make([]object, len(topLevels))
		for i, t := range topLevels {
			objs[i] = object{
				id: t.id, parentID: idRoot, title: t.title, class: classContainer, container: true,
				childCount: -1,
			}
		}
		return window(objs, req)
	case id == idAlbums:
		return albums(library.AlbumFilter{})
	case id == idRecent:
		as, err := lib.RecentlyAdded(ctx, shortListSize)
		if err != nil {
			return nil, 0, err
		}
		return window(s.albumObjects(ctx, as), req)
	case id == idPlayed:
		as, err := lib.RecentlyPlayed(ctx, shortListSize)
		if err != nil {
			return nil, 0, err
		}
		return window(s.albumObjects(ctx, as), req)
	case id == idArtists, id == idAlbumArtists:
		role, prefix := "artist", prefixArtist
		if id == idAlbumArtists {
			role, prefix = "albumartist", prefixAlbumArtist
		}
		page, err := lib.Artists(ctx, library.ArtistFilter{
			Role: role, Cursor: library.EncodeCursor(req.start),
			Limit: req.limit(),
		})
		if err != nil {
			return nil, 0, err
		}
		objs := make([]object, len(page.Items))
		for i, a := range page.Items {
			objs[i] = s.artistObject(ctx, a, prefix, id)
		}
		return objs, page.Total, nil
	case id == idGenres:
		gs, err := lib.Genres(ctx)
		if err != nil {
			return nil, 0, err
		}
		objs := make([]object, len(gs))
		for i, g := range gs {
			objs[i] = genreObject(g)
		}
		return window(objs, req)
	case id == idDecades:
		ds, err := lib.Decades(ctx)
		if err != nil {
			return nil, 0, err
		}
		objs := make([]object, len(ds))
		for i, d := range ds {
			objs[i] = decadeObject(d)
		}
		return window(objs, req)
	case id == idFolders, strings.HasPrefix(id, prefixFolder):
		path := strings.TrimPrefix(id, prefixFolder)
		if id == idFolders {
			path = ""
		}
		f, err := lib.Folder(ctx, path)
		if err != nil {
			return nil, 0, err
		}
		objs := make([]object, 0, len(f.Folders)+len(f.Tracks))
		for _, sub := range f.Folders {
			objs = append(objs, folderObject(sub.Name, sub.Path, id))
		}
		for _, t := range f.Tracks {
			objs = append(objs, s.trackObject(ctx, t, id))
		}
		return window(objs, req)
	case strings.HasPrefix(id, prefixAlbum):
		n, err := parseID(id, prefixAlbum)
		if err != nil {
			return nil, 0, err
		}
		if _, err := lib.Album(ctx, n); err != nil {
			return nil, 0, err
		}
		ts, err := lib.AlbumTracks(ctx, n)
		if err != nil {
			return nil, 0, err
		}
		objs := make([]object, len(ts))
		for i, t := range ts {
			objs[i] = s.trackObject(ctx, t, "")
		}
		return window(objs, req)
	case strings.HasPrefix(id, prefixArtist):
		n, err := parseID(id, prefixArtist)
		if err != nil {
			return nil, 0, err
		}
		if _, err := lib.Artist(ctx, n); err != nil {
			return nil, 0, err
		}
		return albums(library.AlbumFilter{ArtistID: n, Sort: "year"})
	case strings.HasPrefix(id, prefixAlbumArtist):
		n, err := parseID(id, prefixAlbumArtist)
		if err != nil {
			return nil, 0, err
		}
		a, err := lib.Artist(ctx, n)
		if err != nil {
			return nil, 0, err
		}
		return window(s.albumObjects(ctx, append(a.Albums, a.Compilations...)), req)
	case strings.HasPrefix(id, prefixGenre):
		n, err := parseID(id, prefixGenre)
		if err != nil {
			return nil, 0, err
		}
		if _, err := lib.Genre(ctx, n); err != nil {
			return nil, 0, err
		}
		return albums(library.AlbumFilter{GenreID: n})
	case strings.HasPrefix(id, prefixDecade):
		year, err := parseID(id, prefixDecade)
		if err != nil {
			return nil, 0, err
		}
		objs, total, err := albums(library.AlbumFilter{Decade: int(year), Sort: "year"})
		if err == nil && total == 0 {
			err = library.ErrNotFound
		}
		return objs, total, err
	case id == idPlaylists:
		ps, err := lib.Playlists(ctx)
		if err != nil {
			return nil, 0, err
		}
		objs := make([]object, len(ps))
		for i, p := range ps {
			objs[i] = s.playlistObject(ctx, p)
		}
		return window(objs, req)
	case strings.HasPrefix(id, prefixPlaylist):
		plID, _, entry, err := parsePlaylistID(id)
		if err != nil {
			return nil, 0, err
		}
		if entry {
			if _, err := s.metadata(ctx, id); err != nil {
				return nil, 0, err
			}
			return nil, 0, nil // entries are items
		}
		if _, err := lib.Playlist(ctx, plID); err != nil {
			return nil, 0, err
		}
		ts, err := lib.PlaylistTracks(ctx, plID)
		if err != nil {
			return nil, 0, err
		}
		objs := make([]object, len(ts))
		for i, t := range ts {
			objs[i] = s.playlistEntry(ctx, plID, i, t)
		}
		return window(objs, req)
	case strings.HasPrefix(id, prefixTrack):
		if _, err := s.metadata(ctx, id); err != nil {
			return nil, 0, err
		}
		return nil, 0, nil // items have no children
	}
	return nil, 0, errBadID
}

// window returns the requested page of a list that is already in memory.
func window(objs []object, req browseRequest) ([]object, int, error) {
	total := len(objs)
	start := min(req.start, total)
	end := min(start+req.limit(), total)
	return objs[start:end], total, nil
}

func (s *Server) albumObjects(ctx context.Context, as []library.AlbumSummary) []object {
	objs := make([]object, len(as))
	for i, a := range as {
		objs[i] = s.albumObject(ctx, a)
	}
	return objs
}

func (s *Server) albumObject(ctx context.Context, a library.AlbumSummary) object {
	return object{
		id: prefixAlbum + strconv.FormatInt(a.ID, 10), parentID: idAlbums, title: a.Title, class: classAlbum,
		container: true, childCount: a.TrackCount, albumArtist: a.AlbumArtist, year: a.Year,
		artURL: artURL(ctx, a.Artwork),
	}
}

func (s *Server) artistObject(ctx context.Context, a library.ArtistSummary, prefix, parent string) object {
	o := object{
		id: prefix + strconv.FormatInt(a.ID, 10), parentID: parent, title: a.Name, class: classArtist,
		container: true, childCount: -1, artURL: artURL(ctx, a.Artwork),
	}
	if prefix == prefixAlbumArtist {
		o.childCount = a.AlbumCount
	}
	return o
}

// parsePlaylistID reads "pl:<id>" (the playlist) or "pl:<id>/<position>" (an entry).
func parsePlaylistID(id string) (plID int64, pos int, entry bool, err error) {
	head, tail, entry := strings.Cut(strings.TrimPrefix(id, prefixPlaylist), "/")
	plID, err = parseID(head, "")
	if err != nil || !entry {
		return plID, 0, false, err
	}
	n, err := strconv.Atoi(tail)
	if err != nil || n < 0 || strconv.Itoa(n) != tail {
		return 0, 0, false, errBadID
	}
	return plID, n, true, nil
}

func (s *Server) playlistObject(ctx context.Context, p library.PlaylistSummary) object {
	return object{
		id: prefixPlaylist + strconv.FormatInt(p.ID, 10), parentID: idPlaylists, title: p.Name,
		class: classPlaylist, container: true, childCount: p.TrackCount, artURL: artURL(ctx, p.Artwork),
	}
}

// playlistEntry is a track as an entry of a playlist. A track can appear more than
// once in a playlist, so entries have their own IDs and refer to the track.
func (s *Server) playlistEntry(ctx context.Context, plID int64, pos int, t library.Track) object {
	parent := prefixPlaylist + strconv.FormatInt(plID, 10)
	o := s.trackObject(ctx, t, parent)
	o.refID = o.id
	o.id = parent + "/" + strconv.Itoa(pos)
	return o
}

func genreObject(g library.Genre) object {
	return object{
		id: prefixGenre + strconv.FormatInt(g.ID, 10), parentID: idGenres, title: g.Name,
		class: classGenre, container: true, childCount: g.AlbumCount,
	}
}

func decadeObject(d library.Decade) object {
	return object{
		id: prefixDecade + strconv.Itoa(d.Year), parentID: idDecades, title: fmt.Sprintf("%ds", d.Year),
		class: classFolder, container: true, childCount: d.AlbumCount,
	}
}

func folderObject(name, path, parent string) object {
	return object{
		id: prefixFolder + path, parentID: parent, title: name, class: classFolder, container: true,
		childCount: -1,
	}
}

// trackObject renders a track. Its parent is the album, unless parent says otherwise
// (tracks listed in a folder).
func (s *Server) trackObject(ctx context.Context, t library.Track, parent string) object {
	if parent == "" {
		parent = idAlbums
		if t.AlbumID > 0 {
			parent = prefixAlbum + strconv.FormatInt(t.AlbumID, 10)
		}
	}
	mime, _, _ := strings.Cut(t.MIME, ";") // protocolInfo cannot carry MIME parameters
	mime = strings.TrimSpace(mime)
	o := object{
		id: prefixTrack + strconv.FormatInt(t.ID, 10), parentID: parent, title: t.Title, class: classTrack,
		artist: t.Artist, albumArtist: t.AlbumArtist, album: t.Album, year: t.Year, trackNo: t.TrackNo,
		artURL: artURL(ctx, t.Artwork),
		res: &resource{
			url:          baseURL(ctx) + "/stream/" + strconv.FormatInt(t.ID, 10),
			protocolInfo: stream.ProtocolInfo(mime, false),
			duration:     time.Duration(t.DurationMS) * time.Millisecond,
			size:         t.Size, bitsPerSample: t.BitDepth, sampleRate: t.SampleRate, channels: t.Channels,
			bitrate: t.Bitrate,
		},
	}
	if len(t.Genres) > 0 {
		o.genre = t.Genres[0]
	}
	return o
}

func artURL(ctx context.Context, a *library.Artwork) string {
	if a == nil {
		return ""
	}
	return baseURL(ctx) + artwork.Path(a.ID, a.Version, 600)
}

type baseURLKey struct{}

// withBaseURL records the base URL for links in results: the address and port the
// client connected to, so stream and art URLs are reachable from that client.
func withBaseURL(ctx context.Context, r *http.Request) context.Context {
	base := "http://" + r.Host
	if la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if ap, err := netip.ParseAddrPort(la.String()); err == nil {
			base = "http://" + netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()).String()
		}
	}
	return context.WithValue(ctx, baseURLKey{}, base)
}

func baseURL(ctx context.Context) string {
	base, _ := ctx.Value(baseURLKey{}).(string)
	return base
}
