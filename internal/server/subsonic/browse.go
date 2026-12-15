package subsonic

import (
	"context"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/brassy/brassy/internal/library"
)

// ignoredArticles are the articles that sort names move to the end ("Beatles, The").
const ignoredArticles = "The A An"

// songs maps tracks to Children with their stats, artists and genres.
func (a *API) songs(ctx context.Context, ts []library.Track) ([]child, error) {
	ids := make([]int64, len(ts))
	for i, t := range ts {
		ids[i] = t.ID
	}
	details, err := a.Library.TrackDetails(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]child, 0, len(ts))
	for _, t := range ts {
		out = append(out, song(t, details[t.ID]))
	}
	return out, nil
}

func (a *API) albumDetails(ctx context.Context, as []library.AlbumSummary) (map[int64]*library.AlbumDetails, error) {
	ids := make([]int64, len(as))
	for i, al := range as {
		ids[i] = al.ID
	}
	return a.Library.AlbumDetails(ctx, ids)
}

func (a *API) albums(ctx context.Context, as []library.AlbumSummary) ([]albumID3, error) {
	details, err := a.albumDetails(ctx, as)
	if err != nil {
		return nil, err
	}
	out := make([]albumID3, 0, len(as))
	for _, al := range as {
		out = append(out, album(al, details[al.ID]))
	}
	return out, nil
}

func (a *API) albumDirs(ctx context.Context, as []library.AlbumSummary) ([]child, error) {
	details, err := a.albumDetails(ctx, as)
	if err != nil {
		return nil, err
	}
	out := make([]child, 0, len(as))
	for _, al := range as {
		out = append(out, albumDir(al, details[al.ID]))
	}
	return out, nil
}

func (a *API) artistDetails(ctx context.Context, as []library.ArtistSummary) (map[int64]*library.ArtistDetails, error) {
	ids := make([]int64, len(as))
	for i, ar := range as {
		ids[i] = ar.ID
	}
	return a.Library.ArtistDetails(ctx, ids)
}

func (a *API) artists(ctx context.Context, as []library.ArtistSummary) ([]artistID3, error) {
	details, err := a.artistDetails(ctx, as)
	if err != nil {
		return nil, err
	}
	out := make([]artistID3, 0, len(as))
	for _, ar := range as {
		out = append(out, artist(ar, details[ar.ID]))
	}
	return out, nil
}

func (a *API) artistsV1(ctx context.Context, as []library.ArtistSummary) ([]artistV1, error) {
	details, err := a.artistDetails(ctx, as)
	if err != nil {
		return nil, err
	}
	out := make([]artistV1, 0, len(as))
	for _, ar := range as {
		out = append(out, artistV1Of(ar, details[ar.ID]))
	}
	return out, nil
}

// allArtists returns every album artist, by sort name.
func (a *API) allArtists(ctx context.Context) ([]library.ArtistSummary, error) {
	var out []library.ArtistSummary
	cursor := ""
	for {
		page, err := a.Library.Artists(ctx, library.ArtistFilter{Limit: library.MaxLimit, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.Next == nil {
			return out, nil
		}
		cursor = *page.Next
	}
}

// indexName is the index letter an artist is listed under: the first letter of
// the sort name, or "#" for anything else.
func indexName(sortName string) string {
	if r, _ := utf8.DecodeRuneInString(sortName); unicode.IsLetter(r) {
		return strings.ToUpper(string(r))
	}
	return "#"
}

// folderScoped lists the endpoints that take a musicFolderId.
var folderScoped = map[string]bool{
	"getIndexes": true, "getArtists": true, "getAlbumList": true, "getAlbumList2": true,
	"getRandomSongs": true, "getSongsByGenre": true, "getStarred": true, "getStarred2": true,
	"search2": true, "search3": true,
}

// scopeToFolder limits the call to the music folder its musicFolderId names, if any.
// The folder must be one getMusicFolders lists: a switched-on folder.
func (a *API) scopeToFolder(c *call) error {
	s := c.str("musicFolderId")
	if s == "" {
		return nil
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return errNotFound("music folder")
	}
	roots, err := a.Scanner.Roots(c.ctx)
	if err != nil {
		return err
	}
	for _, r := range roots {
		if r.ID == id && r.Enabled {
			c.ctx = library.InFolder(c.ctx, id)
			return nil
		}
	}
	return errNotFound("music folder")
}

func (a *API) getMusicFolders(c *call) (*response, error) {
	roots, err := a.Scanner.Roots(c.ctx)
	if err != nil {
		return nil, err
	}
	mf := &musicFolders{Folders: []musicFolder{}}
	for _, r := range roots {
		if r.Enabled {
			mf.Folders = append(mf.Folders, musicFolder{ID: r.ID, Name: r.Name})
		}
	}
	resp := ok()
	resp.MusicFolders = mf
	return resp, nil
}

func (a *API) getIndexes(c *call) (*response, error) {
	as, err := a.allArtists(c.ctx)
	if err != nil {
		return nil, err
	}
	list, err := a.artistsV1(c.ctx, as)
	if err != nil {
		return nil, err
	}
	stats, err := a.Library.Stats(c.ctx)
	if err != nil {
		return nil, err
	}
	out := &indexes{LastModified: stats.LastScanAt * 1000, IgnoredArticles: ignoredArticles, Index: []index{}}
	for i, ar := range as {
		name := indexName(ar.SortName)
		if n := len(out.Index); n == 0 || out.Index[n-1].Name != name {
			out.Index = append(out.Index, index{Name: name})
		}
		last := &out.Index[len(out.Index)-1]
		last.Artists = append(last.Artists, list[i])
	}
	resp := ok()
	resp.Indexes = out
	return resp, nil
}

func (a *API) getArtists(c *call) (*response, error) {
	as, err := a.allArtists(c.ctx)
	if err != nil {
		return nil, err
	}
	list, err := a.artists(c.ctx, as)
	if err != nil {
		return nil, err
	}
	out := &artistsID3{IgnoredArticles: ignoredArticles, Index: []indexID3{}}
	for i, ar := range as {
		name := indexName(ar.SortName)
		if n := len(out.Index); n == 0 || out.Index[n-1].Name != name {
			out.Index = append(out.Index, indexID3{Name: name})
		}
		last := &out.Index[len(out.Index)-1]
		last.Artists = append(last.Artists, list[i])
	}
	resp := ok()
	resp.Artists = out
	return resp, nil
}

// artistAlbums returns an artist with the albums they are album artist of.
func (a *API) artistAlbums(c *call) (*library.Artist, []library.AlbumSummary, error) {
	s, err := c.required("id")
	if err != nil {
		return nil, nil, err
	}
	id, valid := parseKind(s, prefixArtist)
	if !valid {
		return nil, nil, errNotFound("artist")
	}
	ar, err := a.Library.Artist(c.ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return ar, append(append([]library.AlbumSummary{}, ar.Albums...), ar.Compilations...), nil
}

func (a *API) getArtist(c *call) (*response, error) {
	ar, as, err := a.artistAlbums(c)
	if err != nil {
		return nil, err
	}
	list, err := a.artists(c.ctx, []library.ArtistSummary{ar.ArtistSummary})
	if err != nil {
		return nil, err
	}
	albums, err := a.albums(c.ctx, as)
	if err != nil {
		return nil, err
	}
	resp := ok()
	resp.Artist = &artistWithAlbums{artistID3: list[0], Albums: albums}
	return resp, nil
}

func (a *API) getAlbum(c *call) (*response, error) {
	s, err := c.required("id")
	if err != nil {
		return nil, err
	}
	id, valid := parseKind(s, prefixAlbum)
	if !valid {
		return nil, errNotFound("album")
	}
	al, err := a.Library.Album(c.ctx, id)
	if err != nil {
		return nil, err
	}
	albums, err := a.albums(c.ctx, []library.AlbumSummary{al.AlbumSummary})
	if err != nil {
		return nil, err
	}
	var tracks []library.Track
	for _, d := range al.Discs {
		tracks = append(tracks, d.Tracks...)
	}
	songs, err := a.songs(c.ctx, tracks)
	if err != nil {
		return nil, err
	}
	resp := ok()
	resp.Album = &albumWithSongs{albumID3: albums[0], Songs: songs}
	return resp, nil
}

func (a *API) getSong(c *call) (*response, error) {
	s, err := c.required("id")
	if err != nil {
		return nil, err
	}
	id, valid := parseKind(s, prefixTrack)
	if !valid {
		return nil, errNotFound("song")
	}
	t, err := a.Library.Track(c.ctx, id)
	if err != nil {
		return nil, err
	}
	songs, err := a.songs(c.ctx, []library.Track{*t})
	if err != nil {
		return nil, err
	}
	resp := ok()
	resp.Song = &songs[0]
	return resp, nil
}

// getMusicDirectory lists an artist's albums, or an album's songs. Folder browsing
// follows the tags, as getIndexes lists artists.
func (a *API) getMusicDirectory(c *call) (*response, error) {
	s, err := c.required("id")
	if err != nil {
		return nil, err
	}
	prefix, id, valid := parseID(s)
	if !valid {
		return nil, errNotFound("directory")
	}
	resp := ok()
	switch prefix {
	case prefixArtist:
		ar, as, err := a.artistAlbums(c)
		if err != nil {
			return nil, err
		}
		children, err := a.albumDirs(c.ctx, as)
		if err != nil {
			return nil, err
		}
		dir := &directory{ID: s, Name: ar.Name, Children: children}
		if d, err := a.artistDetails(c.ctx, []library.ArtistSummary{ar.ArtistSummary}); err == nil && d[ar.ID] != nil {
			dir.Starred, dir.UserRating = timestamp(d[ar.ID].StarredAt), d[ar.ID].Rating
		}
		resp.Directory = dir
	case prefixAlbum:
		al, err := a.Library.Album(c.ctx, id)
		if err != nil {
			return nil, err
		}
		var tracks []library.Track
		for _, d := range al.Discs {
			tracks = append(tracks, d.Tracks...)
		}
		children, err := a.songs(c.ctx, tracks)
		if err != nil {
			return nil, err
		}
		dir := &directory{ID: s, Name: al.Title, Children: children}
		if len(al.Artists) > 0 {
			dir.Parent = artistID(al.Artists[0].ID)
		}
		if d, err := a.albumDetails(c.ctx, []library.AlbumSummary{al.AlbumSummary}); err == nil && d[al.ID] != nil {
			dir.Starred, dir.UserRating, dir.PlayCount = timestamp(
				d[al.ID].StarredAt,
			), d[al.ID].Rating, d[al.ID].PlayCount
		}
		resp.Directory = dir
	default:
		return nil, errNotFound("directory")
	}
	return resp, nil
}

func (a *API) getGenres(c *call) (*response, error) {
	gs, err := a.Library.Genres(c.ctx)
	if err != nil {
		return nil, err
	}
	out := &genres{Genres: make([]genre, 0, len(gs))}
	for _, g := range gs {
		out.Genres = append(out.Genres, genre{Name: g.Name, SongCount: g.TrackCount, AlbumCount: g.AlbumCount})
	}
	resp := ok()
	resp.Genres = out
	return resp, nil
}

// Brassy has no artist biographies, album notes or similarity data. These endpoints
// answer with empty results, as apps call them on every artist and album page.

func (a *API) getArtistInfo(*call) (*response, error) {
	r := ok()
	r.ArtistInfo = &artistInfo{}
	return r, nil
}

func (a *API) getArtistInfo2(*call) (*response, error) {
	r := ok()
	r.ArtistInfo2 = &artistInfo{}
	return r, nil
}

func (a *API) getAlbumInfo(*call) (*response, error) {
	r := ok()
	r.AlbumInfo = &albumInfo{}
	return r, nil
}

func (a *API) getTopSongs(*call) (*response, error) {
	r := ok()
	r.TopSongs = &songs{Songs: []child{}}
	return r, nil
}

func (a *API) getSimilarSongs(*call) (*response, error) {
	r := ok()
	r.SimilarSongs = &songs{Songs: []child{}}
	return r, nil
}

func (a *API) getSimilarSongs2(*call) (*response, error) {
	r := ok()
	r.SimilarSongs2 = &songs{Songs: []child{}}
	return r, nil
}
