package library

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NameKey lowercases, applies NFKC, trims and collapses internal whitespace. The
// scanner stores it as artist.name_key, so names that differ only in case or spacing
// are one artist.
func NameKey(s string) string {
	s = norm.NFKC.String(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
}

// editionRe matches one trailing edition marker on a name key: a bracketed group or
// a " - " suffix naming a remaster, deluxe or other reissue. Live recordings are
// different albums, so "live" is not a marker.
var editionRe = func() *regexp.Regexp {
	word := `\b(?:remaster(?:ed)?|deluxe|edition|expanded|anniversary|reissue|bonus|mono|stereo|version)\b`
	return regexp.MustCompile(`\s*(?:[(\[][^()\[\]]*` + word + `[^()\[\]]*[)\]]|-\s+[^-]*` + word + `[^-]*)$`)
}()

// EditionKey is NameKey with trailing edition markers removed, so that
// "Abbey Road (Remastered 2019)" and "Abbey Road - Super Deluxe Edition" both
// give "abbey road".
func EditionKey(s string) string {
	k := NameKey(s)
	for {
		next := editionRe.ReplaceAllString(k, "")
		if next == k || next == "" {
			return k
		}
		k = next
	}
}

// MatchQuery names an artist and optionally one of their albums, as another
// service such as Spotify spells them.
type MatchQuery struct {
	Artist string `json:"artist"`
	Album  string `json:"album,omitempty"`
}

// MatchResult is the local artist and album a MatchQuery found, zero when none.
// Exact is false when the album matched only once edition markers were removed.
type MatchResult struct {
	ArtistID int64 `json:"artistId,omitempty"`
	AlbumID  int64 `json:"albumId,omitempty"`
	Exact    bool  `json:"exact,omitempty"`
}

// MaxMatch caps the queries in one Match call.
const MaxMatch = 50

type matchAlbum struct {
	id    int64
	title string
}

// Match looks each query up among the visible artists and the albums credited to
// them, so a compilation matches under "Various Artists". An album needs its
// artist to match: titles alone collide too often ("Greatest Hits").
func (s *Service) Match(ctx context.Context, qs []MatchQuery) ([]MatchResult, error) {
	if len(qs) > MaxMatch {
		return nil, ErrInvalid
	}
	artists := map[string]int64{}
	albums := map[string][]matchAlbum{}
	out := make([]MatchResult, len(qs))
	for i, q := range qs {
		key := NameKey(q.Artist)
		if key == "" {
			continue
		}
		id, seen := artists[key]
		if !seen {
			err := s.queryRow(ctx, `SELECT IFNULL(MIN(id), 0) FROM visible_artist WHERE name_key = ?`, key).Scan(&id)
			if err != nil {
				return nil, err
			}
			artists[key] = id
		}
		if id == 0 {
			continue
		}
		out[i].ArtistID = id
		if q.Album == "" {
			continue
		}
		list, seen := albums[key]
		if !seen {
			var err error
			if list, err = s.artistAlbums(ctx, key); err != nil {
				return nil, err
			}
			albums[key] = list
		}
		out[i].AlbumID, out[i].Exact = pickAlbum(list, q.Album)
	}
	return out, nil
}

func (s *Service) artistAlbums(ctx context.Context, key string) ([]matchAlbum, error) {
	rows, err := s.query(ctx, `SELECT DISTINCT a.id, a.title FROM visible_album a
		JOIN album_artist aa ON aa.album_id = a.id JOIN artist ar ON ar.id = aa.artist_id
		WHERE ar.name_key = ? ORDER BY a.id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []matchAlbum
	for rows.Next() {
		var m matchAlbum
		if err := rows.Scan(&m.id, &m.title); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// pickAlbum prefers a title that matches as it is over one that matches only
// without edition markers.
func pickAlbum(list []matchAlbum, title string) (id int64, exact bool) {
	key, edition := NameKey(title), EditionKey(title)
	for _, a := range list {
		if NameKey(a.title) == key {
			return a.id, true
		}
	}
	for _, a := range list {
		if EditionKey(a.title) == edition {
			return a.id, false
		}
	}
	return 0, false
}
