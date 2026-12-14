package subsonic

import (
	"strings"

	"github.com/brassy/brassy/internal/library"
)

// albumListPage returns the albums getAlbumList and getAlbumList2 ask for.
func (a *API) albumListPage(c *call) ([]library.AlbumSummary, error) {
	typ, err := c.required("type")
	if err != nil {
		return nil, err
	}
	size, err := c.int("size", 10)
	if err != nil {
		return nil, err
	}
	size = min(max(size, 1), library.MaxLimit)
	offset, err := c.int("offset", 0)
	if err != nil {
		return nil, err
	}
	offset = max(offset, 0)
	f := library.AlbumFilter{Limit: size, Cursor: library.EncodeCursor(offset)}
	switch typ {
	case "random":
		return a.Library.RandomAlbums(c.ctx, size)
	case "newest":
		f.Sort = "added"
	case "alphabeticalByName":
		f.Sort = "title"
	case "alphabeticalByArtist":
		f.Sort = "artist"
	case "byYear":
		from, err := c.int("fromYear", 0)
		if err != nil {
			return nil, err
		}
		to, err := c.int("toYear", 0)
		if err != nil {
			return nil, err
		}
		if c.str("fromYear") == "" || c.str("toYear") == "" {
			return nil, errMissing("fromYear and toYear")
		}
		f.Sort, f.YearFrom, f.YearTo = "year", from, to
		if from > to {
			f.Order, f.YearFrom, f.YearTo = "desc", to, from
		}
	case "byGenre":
		name, err := c.required("genre")
		if err != nil {
			return nil, err
		}
		gid, found := a.genreID(c, name)
		if !found {
			return []library.AlbumSummary{}, nil
		}
		f.Sort, f.GenreID = "title", gid
	case "frequent", "recent", "starred", "highest":
		return a.Library.AlbumsByActivity(c.ctx, typ, size, offset)
	default:
		return nil, &apiError{Code: codeGeneric, Message: "unknown list type: " + typ}
	}
	page, err := a.Library.Albums(c.ctx, f)
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

func (a *API) getAlbumList(c *call) (*response, error) {
	as, err := a.albumListPage(c)
	if err != nil {
		return nil, err
	}
	dirs, err := a.albumDirs(c.ctx, as)
	if err != nil {
		return nil, err
	}
	r := ok()
	r.AlbumList = &albumList{Albums: dirs}
	return r, nil
}

func (a *API) getAlbumList2(c *call) (*response, error) {
	as, err := a.albumListPage(c)
	if err != nil {
		return nil, err
	}
	albums, err := a.albums(c.ctx, as)
	if err != nil {
		return nil, err
	}
	r := ok()
	r.AlbumList2 = &albumList2{Albums: albums}
	return r, nil
}

// genreID resolves a genre name; ok is false when there is no such genre.
func (a *API) genreID(c *call, name string) (int64, bool) {
	if name == "" {
		return 0, true
	}
	g, err := a.Library.GenreByName(c.ctx, name)
	if err != nil {
		return 0, false
	}
	return g.ID, true
}

func (a *API) getRandomSongs(c *call) (*response, error) {
	size, err := c.int("size", 10)
	if err != nil {
		return nil, err
	}
	from, err := c.int("fromYear", 0)
	if err != nil {
		return nil, err
	}
	to, err := c.int("toYear", 0)
	if err != nil {
		return nil, err
	}
	r := ok()
	r.RandomSongs = &songs{Songs: []child{}}
	gid, found := a.genreID(c, c.str("genre"))
	if !found {
		return r, nil
	}
	ts, err := a.Library.ListTracks(c.ctx, library.TrackFilter{
		GenreID: gid, YearFrom: from, YearTo: to, Random: true,
		Limit: min(max(size, 1), library.MaxLimit),
	})
	if err != nil {
		return nil, err
	}
	if r.RandomSongs.Songs, err = a.songs(c.ctx, ts); err != nil {
		return nil, err
	}
	return r, nil
}

func (a *API) getSongsByGenre(c *call) (*response, error) {
	name, err := c.required("genre")
	if err != nil {
		return nil, err
	}
	count, err := c.int("count", 10)
	if err != nil {
		return nil, err
	}
	offset, err := c.int("offset", 0)
	if err != nil {
		return nil, err
	}
	r := ok()
	r.SongsByGenre = &songs{Songs: []child{}}
	gid, found := a.genreID(c, name)
	if !found {
		return r, nil
	}
	ts, err := a.Library.ListTracks(c.ctx, library.TrackFilter{
		GenreID: gid, Limit: min(max(count, 1), library.MaxLimit),
		Offset: offset,
	})
	if err != nil {
		return nil, err
	}
	if r.SongsByGenre.Songs, err = a.songs(c.ctx, ts); err != nil {
		return nil, err
	}
	return r, nil
}

// lists maps a search result to both payload shapes.
func (a *API) lists(c *call, res *library.SearchResult, v2 bool) (*starred, *starred2, error) {
	songs, err := a.songs(c.ctx, res.Tracks)
	if err != nil {
		return nil, nil, err
	}
	if v2 {
		artists, err := a.artists(c.ctx, res.Artists)
		if err != nil {
			return nil, nil, err
		}
		albums, err := a.albums(c.ctx, res.Albums)
		if err != nil {
			return nil, nil, err
		}
		return nil, &starred2{Artists: artists, Albums: albums, Songs: songs}, nil
	}
	artists, err := a.artistsV1(c.ctx, res.Artists)
	if err != nil {
		return nil, nil, err
	}
	albums, err := a.albumDirs(c.ctx, res.Albums)
	if err != nil {
		return nil, nil, err
	}
	return &starred{Artists: artists, Albums: albums, Songs: songs}, nil, nil
}

func (a *API) getStarred(c *call) (*response, error) {
	res, err := a.Library.Starred(c.ctx)
	if err != nil {
		return nil, err
	}
	r := ok()
	if r.Starred, _, err = a.lists(c, res, false); err != nil {
		return nil, err
	}
	return r, nil
}

func (a *API) getStarred2(c *call) (*response, error) {
	res, err := a.Library.Starred(c.ctx)
	if err != nil {
		return nil, err
	}
	r := ok()
	if _, r.Starred2, err = a.lists(c, res, true); err != nil {
		return nil, err
	}
	return r, nil
}

// getNowPlaying is empty: Brassy does not track what Subsonic clients are playing.
func (a *API) getNowPlaying(*call) (*response, error) {
	r := ok()
	r.NowPlaying = &nowPlaying{Entries: []child{}}
	return r, nil
}

// search runs search2 and search3. An empty query lists everything, which apps
// use to sync the whole library.
func (a *API) search(c *call) (*library.SearchResult, error) {
	q := c.str("query")
	if _, present := c.r.Form["query"]; !present {
		return nil, errMissing("query")
	}
	// Some apps send `""` for an empty query.
	q = strings.TrimSpace(strings.Trim(strings.TrimSpace(q), `"`))
	window := func(count, offset string) (library.Window, error) {
		n, err := c.int(count, 20)
		if err != nil {
			return library.Window{}, err
		}
		o, err := c.int(offset, 0)
		if err != nil {
			return library.Window{}, err
		}
		return library.Window{Limit: max(n, 0), Offset: o}, nil
	}
	ar, err := window("artistCount", "artistOffset")
	if err != nil {
		return nil, err
	}
	al, err := window("albumCount", "albumOffset")
	if err != nil {
		return nil, err
	}
	so, err := window("songCount", "songOffset")
	if err != nil {
		return nil, err
	}
	return a.Library.SearchWindows(c.ctx, q, ar, al, so)
}

func (a *API) search2(c *call) (*response, error) {
	res, err := a.search(c)
	if err != nil {
		return nil, err
	}
	r := ok()
	if r.SearchResult2, _, err = a.lists(c, res, false); err != nil {
		return nil, err
	}
	return r, nil
}

func (a *API) search3(c *call) (*response, error) {
	res, err := a.search(c)
	if err != nil {
		return nil, err
	}
	r := ok()
	if _, r.SearchResult3, err = a.lists(c, res, true); err != nil {
		return nil, err
	}
	return r, nil
}
