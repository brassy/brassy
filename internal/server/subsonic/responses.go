package subsonic

import (
	"encoding/xml"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/brassy/brassy/internal/library"
)

// response is the subsonic-response envelope. Each endpoint fills one payload field.
// Struct tags describe both encodings: XML attributes and child elements, and the
// JSON keys used for the same values.
type response struct {
	XMLName       xml.Name  `xml:"subsonic-response"  json:"-"`
	Xmlns         string    `xml:"xmlns,attr"         json:"-"`
	Status        string    `xml:"status,attr"        json:"status"`
	Version       string    `xml:"version,attr"       json:"version"`
	Type          string    `xml:"type,attr"          json:"type"`
	ServerVersion string    `xml:"serverVersion,attr" json:"serverVersion"`
	OpenSubsonic  bool      `xml:"openSubsonic,attr"  json:"openSubsonic"`
	Error         *apiError `xml:"error,omitempty"    json:"error,omitempty"`

	License                *license             `xml:"license,omitempty"                json:"license,omitempty"`
	OpenSubsonicExtensions *[]extension         `xml:"openSubsonicExtensions,omitempty" json:"openSubsonicExtensions,omitempty"`
	User                   *user                `xml:"user,omitempty"                   json:"user,omitempty"`
	ScanStatus             *scanStatus          `xml:"scanStatus,omitempty"             json:"scanStatus,omitempty"`
	MusicFolders           *musicFolders        `xml:"musicFolders,omitempty"           json:"musicFolders,omitempty"`
	Indexes                *indexes             `xml:"indexes,omitempty"                json:"indexes,omitempty"`
	Directory              *directory           `xml:"directory,omitempty"              json:"directory,omitempty"`
	Artists                *artistsID3          `xml:"artists,omitempty"                json:"artists,omitempty"`
	Artist                 *artistWithAlbums    `xml:"artist,omitempty"                 json:"artist,omitempty"`
	Album                  *albumWithSongs      `xml:"album,omitempty"                  json:"album,omitempty"`
	Song                   *child               `xml:"song,omitempty"                   json:"song,omitempty"`
	Genres                 *genres              `xml:"genres,omitempty"                 json:"genres,omitempty"`
	ArtistInfo             *artistInfo          `xml:"artistInfo,omitempty"             json:"artistInfo,omitempty"`
	ArtistInfo2            *artistInfo          `xml:"artistInfo2,omitempty"            json:"artistInfo2,omitempty"`
	AlbumInfo              *albumInfo           `xml:"albumInfo,omitempty"              json:"albumInfo,omitempty"`
	TopSongs               *songs               `xml:"topSongs,omitempty"               json:"topSongs,omitempty"`
	SimilarSongs           *songs               `xml:"similarSongs,omitempty"           json:"similarSongs,omitempty"`
	SimilarSongs2          *songs               `xml:"similarSongs2,omitempty"          json:"similarSongs2,omitempty"`
	AlbumList              *albumList           `xml:"albumList,omitempty"              json:"albumList,omitempty"`
	AlbumList2             *albumList2          `xml:"albumList2,omitempty"             json:"albumList2,omitempty"`
	RandomSongs            *songs               `xml:"randomSongs,omitempty"            json:"randomSongs,omitempty"`
	SongsByGenre           *songs               `xml:"songsByGenre,omitempty"           json:"songsByGenre,omitempty"`
	Starred                *starred             `xml:"starred,omitempty"                json:"starred,omitempty"`
	Starred2               *starred2            `xml:"starred2,omitempty"               json:"starred2,omitempty"`
	NowPlaying             *nowPlaying          `xml:"nowPlaying,omitempty"             json:"nowPlaying,omitempty"`
	SearchResult2          *starred             `xml:"searchResult2,omitempty"          json:"searchResult2,omitempty"`
	SearchResult3          *starred2            `xml:"searchResult3,omitempty"          json:"searchResult3,omitempty"`
	Playlists              *playlists           `xml:"playlists,omitempty"              json:"playlists,omitempty"`
	Playlist               *playlistWithEntries `xml:"playlist,omitempty"               json:"playlist,omitempty"`
}

type license struct {
	Valid bool `xml:"valid,attr" json:"valid"`
}

type extension struct {
	Name     string `xml:"name,attr" json:"name"`
	Versions []int  `xml:"versions"  json:"versions"`
}

type user struct {
	Username          string  `xml:"username,attr"            json:"username"`
	ScrobblingEnabled bool    `xml:"scrobblingEnabled,attr"   json:"scrobblingEnabled"`
	AdminRole         bool    `xml:"adminRole,attr"           json:"adminRole"`
	SettingsRole      bool    `xml:"settingsRole,attr"        json:"settingsRole"`
	DownloadRole      bool    `xml:"downloadRole,attr"        json:"downloadRole"`
	UploadRole        bool    `xml:"uploadRole,attr"          json:"uploadRole"`
	PlaylistRole      bool    `xml:"playlistRole,attr"        json:"playlistRole"`
	CoverArtRole      bool    `xml:"coverArtRole,attr"        json:"coverArtRole"`
	CommentRole       bool    `xml:"commentRole,attr"         json:"commentRole"`
	PodcastRole       bool    `xml:"podcastRole,attr"         json:"podcastRole"`
	StreamRole        bool    `xml:"streamRole,attr"          json:"streamRole"`
	JukeboxRole       bool    `xml:"jukeboxRole,attr"         json:"jukeboxRole"`
	ShareRole         bool    `xml:"shareRole,attr"           json:"shareRole"`
	VideoConversion   bool    `xml:"videoConversionRole,attr" json:"videoConversionRole"`
	Folders           []int64 `xml:"folder"                   json:"folder"`
}

type scanStatus struct {
	Scanning bool  `xml:"scanning,attr" json:"scanning"`
	Count    int64 `xml:"count,attr"    json:"count"`
}

type musicFolders struct {
	Folders []musicFolder `xml:"musicFolder" json:"musicFolder"`
}

type musicFolder struct {
	ID   int64  `xml:"id,attr"   json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

type indexes struct {
	LastModified    int64   `xml:"lastModified,attr"    json:"lastModified"`
	IgnoredArticles string  `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []index `xml:"index"                json:"index"`
}

type index struct {
	Name    string     `xml:"name,attr" json:"name"`
	Artists []artistV1 `xml:"artist"    json:"artist"`
}

// artistV1 is an artist in the folder-based API (getIndexes, getStarred).
type artistV1 struct {
	ID         string `xml:"id,attr"                   json:"id"`
	Name       string `xml:"name,attr"                 json:"name"`
	CoverArt   string `xml:"coverArt,attr,omitempty"   json:"coverArt,omitempty"`
	AlbumCount int    `xml:"albumCount,attr"           json:"albumCount"`
	Starred    string `xml:"starred,attr,omitempty"    json:"starred,omitempty"`
	UserRating int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
}

type directory struct {
	ID         string  `xml:"id,attr"                   json:"id"`
	Parent     string  `xml:"parent,attr,omitempty"     json:"parent,omitempty"`
	Name       string  `xml:"name,attr"                 json:"name"`
	Starred    string  `xml:"starred,attr,omitempty"    json:"starred,omitempty"`
	UserRating int     `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	PlayCount  int64   `xml:"playCount,attr,omitempty"  json:"playCount,omitempty"`
	Children   []child `xml:"child"                     json:"child"`
}

type artistsID3 struct {
	IgnoredArticles string     `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []indexID3 `xml:"index"                json:"index"`
}

type indexID3 struct {
	Name    string      `xml:"name,attr" json:"name"`
	Artists []artistID3 `xml:"artist"    json:"artist"`
}

type artistID3 struct {
	ID         string   `xml:"id,attr"                   json:"id"`
	Name       string   `xml:"name,attr"                 json:"name"`
	CoverArt   string   `xml:"coverArt,attr,omitempty"   json:"coverArt,omitempty"`
	AlbumCount int      `xml:"albumCount,attr"           json:"albumCount"`
	Starred    string   `xml:"starred,attr,omitempty"    json:"starred,omitempty"`
	UserRating int      `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	SortName   string   `xml:"sortName,attr"             json:"sortName"`
	Roles      []string `xml:"roles,omitempty"           json:"roles"`
}

type artistWithAlbums struct {
	artistID3
	Albums []albumID3 `xml:"album" json:"album"`
}

// artistRef is an artist named on an album or song (OpenSubsonic).
type artistRef struct {
	ID   string `xml:"id,attr"   json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

type itemGenre struct {
	Name string `xml:"name,attr" json:"name"`
}

type itemDate struct {
	Year int `xml:"year,attr,omitempty" json:"year,omitempty"`
}

type albumID3 struct {
	ID            string      `xml:"id,attr"                       json:"id"`
	Name          string      `xml:"name,attr"                     json:"name"`
	Artist        string      `xml:"artist,attr,omitempty"         json:"artist,omitempty"`
	ArtistID      string      `xml:"artistId,attr,omitempty"       json:"artistId,omitempty"`
	CoverArt      string      `xml:"coverArt,attr,omitempty"       json:"coverArt,omitempty"`
	SongCount     int         `xml:"songCount,attr"                json:"songCount"`
	Duration      int64       `xml:"duration,attr"                 json:"duration"`
	PlayCount     int64       `xml:"playCount,attr"                json:"playCount"`
	Created       string      `xml:"created,attr"                  json:"created"`
	Starred       string      `xml:"starred,attr,omitempty"        json:"starred,omitempty"`
	Year          int         `xml:"year,attr,omitempty"           json:"year,omitempty"`
	Genre         string      `xml:"genre,attr,omitempty"          json:"genre,omitempty"`
	Played        string      `xml:"played,attr,omitempty"         json:"played,omitempty"`
	UserRating    int         `xml:"userRating,attr"               json:"userRating"`
	MusicBrainzID string      `xml:"musicBrainzId,attr"            json:"musicBrainzId"`
	Genres        []itemGenre `xml:"genres"                        json:"genres"`
	Artists       []artistRef `xml:"artists"                       json:"artists"`
	DisplayArtist string      `xml:"displayArtist,attr"            json:"displayArtist"`
	SortName      string      `xml:"sortName,attr"                 json:"sortName"`
	IsCompilation bool        `xml:"isCompilation,attr"            json:"isCompilation"`
	OriginalDate  *itemDate   `xml:"originalReleaseDate,omitempty" json:"originalReleaseDate,omitempty"`
	ReleaseTypes  []string    `xml:"releaseTypes"                  json:"releaseTypes"`
	RecordLabels  []itemGenre `xml:"recordLabels"                  json:"recordLabels"`
	Moods         []string    `xml:"moods"                         json:"moods"`
}

type albumWithSongs struct {
	albumID3
	Songs []child `xml:"song" json:"song"`
}

type replayGain struct {
	TrackGain *float64 `xml:"trackGain,attr,omitempty" json:"trackGain,omitempty"`
	AlbumGain *float64 `xml:"albumGain,attr,omitempty" json:"albumGain,omitempty"`
}

// child is a song, or a directory in the folder-based API.
type child struct {
	ID                 string      `xml:"id,attr"                           json:"id"`
	Parent             string      `xml:"parent,attr,omitempty"             json:"parent,omitempty"`
	IsDir              bool        `xml:"isDir,attr"                        json:"isDir"`
	Title              string      `xml:"title,attr"                        json:"title"`
	Name               string      `xml:"name,attr,omitempty"               json:"name,omitempty"`
	Album              string      `xml:"album,attr,omitempty"              json:"album,omitempty"`
	Artist             string      `xml:"artist,attr,omitempty"             json:"artist,omitempty"`
	Track              int         `xml:"track,attr,omitempty"              json:"track,omitempty"`
	Year               int         `xml:"year,attr,omitempty"               json:"year,omitempty"`
	Genre              string      `xml:"genre,attr,omitempty"              json:"genre,omitempty"`
	CoverArt           string      `xml:"coverArt,attr,omitempty"           json:"coverArt,omitempty"`
	Size               int64       `xml:"size,attr,omitempty"               json:"size,omitempty"`
	ContentType        string      `xml:"contentType,attr,omitempty"        json:"contentType,omitempty"`
	Suffix             string      `xml:"suffix,attr,omitempty"             json:"suffix,omitempty"`
	Duration           int64       `xml:"duration,attr,omitempty"           json:"duration,omitempty"`
	BitRate            int         `xml:"bitRate,attr,omitempty"            json:"bitRate,omitempty"`
	Path               string      `xml:"path,attr,omitempty"               json:"path,omitempty"`
	IsVideo            bool        `xml:"isVideo,attr"                      json:"isVideo"`
	UserRating         int         `xml:"userRating,attr,omitempty"         json:"userRating,omitempty"`
	PlayCount          int64       `xml:"playCount,attr,omitempty"          json:"playCount,omitempty"`
	DiscNumber         int         `xml:"discNumber,attr,omitempty"         json:"discNumber,omitempty"`
	Created            string      `xml:"created,attr,omitempty"            json:"created,omitempty"`
	Starred            string      `xml:"starred,attr,omitempty"            json:"starred,omitempty"`
	AlbumID            string      `xml:"albumId,attr,omitempty"            json:"albumId,omitempty"`
	ArtistID           string      `xml:"artistId,attr,omitempty"           json:"artistId,omitempty"`
	Type               string      `xml:"type,attr,omitempty"               json:"type,omitempty"`
	MediaType          string      `xml:"mediaType,attr,omitempty"          json:"mediaType,omitempty"`
	BitDepth           int         `xml:"bitDepth,attr,omitempty"           json:"bitDepth,omitempty"`
	SamplingRate       int         `xml:"samplingRate,attr,omitempty"       json:"samplingRate,omitempty"`
	ChannelCount       int         `xml:"channelCount,attr,omitempty"       json:"channelCount,omitempty"`
	Played             string      `xml:"played,attr,omitempty"             json:"played,omitempty"`
	MusicBrainzID      string      `xml:"musicBrainzId,attr,omitempty"      json:"musicBrainzId,omitempty"`
	Genres             []itemGenre `xml:"genres,omitempty"                  json:"genres,omitempty"`
	Artists            []artistRef `xml:"artists,omitempty"                 json:"artists,omitempty"`
	DisplayArtist      string      `xml:"displayArtist,attr,omitempty"      json:"displayArtist,omitempty"`
	AlbumArtists       []artistRef `xml:"albumArtists,omitempty"            json:"albumArtists,omitempty"`
	DisplayAlbumArtist string      `xml:"displayAlbumArtist,attr,omitempty" json:"displayAlbumArtist,omitempty"`
	ReplayGain         *replayGain `xml:"replayGain,omitempty"              json:"replayGain,omitempty"`
}

type genres struct {
	Genres []genre `xml:"genre" json:"genre"`
}

type genre struct {
	Name       string `xml:",chardata"       json:"value"`
	SongCount  int    `xml:"songCount,attr"  json:"songCount"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
}

type artistInfo struct {
	Biography     string `xml:"biography,omitempty"     json:"biography,omitempty"`
	MusicBrainzID string `xml:"musicBrainzId,omitempty" json:"musicBrainzId,omitempty"`
}

type albumInfo struct {
	Notes         string `xml:"notes,omitempty"         json:"notes,omitempty"`
	MusicBrainzID string `xml:"musicBrainzId,omitempty" json:"musicBrainzId,omitempty"`
}

type songs struct {
	Songs []child `xml:"song" json:"song"`
}

type albumList struct {
	Albums []child `xml:"album" json:"album"`
}

type albumList2 struct {
	Albums []albumID3 `xml:"album" json:"album"`
}

// starred is getStarred's and search2's payload, in the folder-based shapes.
type starred struct {
	Artists []artistV1 `xml:"artist" json:"artist"`
	Albums  []child    `xml:"album"  json:"album"`
	Songs   []child    `xml:"song"   json:"song"`
}

// starred2 is getStarred2's and search3's payload.
type starred2 struct {
	Artists []artistID3 `xml:"artist" json:"artist"`
	Albums  []albumID3  `xml:"album"  json:"album"`
	Songs   []child     `xml:"song"   json:"song"`
}

type nowPlaying struct {
	Entries []child `xml:"entry" json:"entry"`
}

type playlists struct {
	Playlists []playlist `xml:"playlist" json:"playlist"`
}

type playlist struct {
	ID        string `xml:"id,attr"                 json:"id"`
	Name      string `xml:"name,attr"               json:"name"`
	Comment   string `xml:"comment,attr,omitempty"  json:"comment,omitempty"`
	Owner     string `xml:"owner,attr,omitempty"    json:"owner,omitempty"`
	Public    bool   `xml:"public,attr"             json:"public"`
	SongCount int    `xml:"songCount,attr"          json:"songCount"`
	Duration  int64  `xml:"duration,attr"           json:"duration"`
	Created   string `xml:"created,attr"            json:"created"`
	Changed   string `xml:"changed,attr"            json:"changed"`
	CoverArt  string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	ReadOnly  bool   `xml:"readonly,attr"           json:"readonly"`
}

type playlistWithEntries struct {
	playlist
	Entries []child `xml:"entry" json:"entry"`
}

// IDs are opaque strings to clients. A prefix keeps tracks, albums, artists,
// playlists and artwork apart, so getCoverArt and star can tell them apart too.
const (
	prefixArtist   = "ar-"
	prefixAlbum    = "al-"
	prefixTrack    = "tr-"
	prefixPlaylist = "pl-"
	prefixArtwork  = "co-"
)

func artistID(id int64) string   { return prefixArtist + strconv.FormatInt(id, 10) }
func albumID(id int64) string    { return prefixAlbum + strconv.FormatInt(id, 10) }
func trackID(id int64) string    { return prefixTrack + strconv.FormatInt(id, 10) }
func playlistID(id int64) string { return prefixPlaylist + strconv.FormatInt(id, 10) }

func coverArt(a *library.Artwork) string {
	if a == nil {
		return ""
	}
	id := prefixArtwork + strconv.FormatInt(a.ID, 10)
	if a.Version != "" {
		id += "-" + a.Version // clients cache by this id, and artwork ids can be reused
	}
	return id
}

// parseID splits a prefixed id. Bare numbers are taken as tracks.
func parseID(s string) (prefix string, id int64, ok bool) {
	for _, p := range []string{prefixArtist, prefixAlbum, prefixTrack, prefixPlaylist, prefixArtwork} {
		if rest, found := strings.CutPrefix(s, p); found {
			if p == prefixArtwork {
				rest, _, _ = strings.Cut(rest, "-")
			}
			n, err := strconv.ParseInt(rest, 10, 64)
			return p, n, err == nil && n > 0
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return prefixTrack, n, err == nil && n > 0
}

// parseKind parses an id that must have the given prefix.
func parseKind(s, prefix string) (int64, bool) {
	p, id, ok := parseID(s)
	return id, ok && p == prefix
}

// timestamp formats Unix seconds as ISO 8601, or "" for zero.
func timestamp(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).UTC().Format("2006-01-02T15:04:05Z")
}

func seconds(ms int64) int64 { return (ms + 500) / 1000 }

func artistRefs(refs []library.ArtistRef) []artistRef {
	out := make([]artistRef, 0, len(refs))
	for _, r := range refs {
		out = append(out, artistRef{ID: artistID(r.ID), Name: r.Name})
	}
	return out
}

func itemGenres(names []string) []itemGenre {
	out := make([]itemGenre, 0, len(names))
	for _, n := range names {
		out = append(out, itemGenre{Name: n})
	}
	return out
}

// song maps a track to a Child. d may be nil.
func song(t library.Track, d *library.TrackDetails) child {
	c := child{
		ID: trackID(t.ID), Title: t.Title, Album: t.Album, Artist: t.Artist, Track: t.TrackNo, Year: t.Year,
		CoverArt: coverArt(t.Artwork), Size: t.Size, ContentType: t.MIME,
		Suffix:   strings.TrimPrefix(strings.ToLower(path.Ext(t.RelPath)), "."),
		Duration: seconds(t.DurationMS), BitRate: t.Bitrate, Path: t.RelPath, DiscNumber: t.DiscNo,
		Type: "music", MediaType: "song", BitDepth: t.BitDepth, SamplingRate: t.SampleRate, ChannelCount: t.Channels,
		MusicBrainzID: t.MBID, DisplayArtist: t.Artist, DisplayAlbumArtist: t.AlbumArtist,
		Genres: []itemGenre{}, Artists: []artistRef{}, AlbumArtists: []artistRef{},
	}
	if t.AlbumID > 0 {
		c.Parent, c.AlbumID = albumID(t.AlbumID), albumID(t.AlbumID)
	}
	if t.RGTrackGain != nil || t.RGAlbumGain != nil {
		c.ReplayGain = &replayGain{TrackGain: t.RGTrackGain, AlbumGain: t.RGAlbumGain}
	}
	if len(t.Genres) > 0 {
		c.Genre, c.Genres = t.Genres[0], itemGenres(t.Genres)
	}
	if len(t.Artists) > 0 {
		c.ArtistID, c.Artists = artistID(t.Artists[0].ID), artistRefs(t.Artists)
	}
	if d != nil {
		c.PlayCount, c.Played, c.Starred, c.UserRating = d.PlayCount, timestamp(
			d.LastPlayed,
		), timestamp(
			d.StarredAt,
		), d.Rating
		c.Created = timestamp(d.AddedAt)
		if len(d.Artists) > 0 {
			c.ArtistID, c.Artists = artistID(d.Artists[0].ID), artistRefs(d.Artists)
		}
		c.AlbumArtists = artistRefs(d.AlbumArtists)
		if len(d.Genres) > 0 {
			c.Genre, c.Genres = d.Genres[0], itemGenres(d.Genres)
		}
	}
	return c
}

// album maps an album to an AlbumID3. d may be nil.
func album(a library.AlbumSummary, d *library.AlbumDetails) albumID3 {
	out := albumID3{
		ID:            albumID(a.ID),
		Name:          a.Title,
		Artist:        a.AlbumArtist,
		CoverArt:      coverArt(a.Artwork),
		SongCount:     a.TrackCount,
		Duration:      seconds(a.DurationMS),
		Created:       timestamp(a.AddedAt),
		Year:          a.Year,
		DisplayArtist: a.AlbumArtist,
		SortName:      a.Title,
		IsCompilation: a.Compilation,
		Genres:        []itemGenre{},
		Artists:       []artistRef{},
		ReleaseTypes:  []string{},
		RecordLabels:  []itemGenre{},
		Moods:         []string{},
	}
	if out.Created == "" {
		out.Created = timestamp(1)
	}
	if d != nil {
		out.PlayCount, out.Played, out.Starred, out.UserRating = d.PlayCount, timestamp(
			d.LastPlayed,
		), timestamp(
			d.StarredAt,
		), d.Rating
		out.MusicBrainzID = d.MBID
		out.Artists = artistRefs(d.Artists)
		if len(d.Artists) > 0 {
			out.ArtistID = artistID(d.Artists[0].ID)
		}
		out.Genres = itemGenres(d.Genres)
		if len(d.Genres) > 0 {
			out.Genre = d.Genres[0]
		}
		if d.OriginalYear > 0 {
			out.OriginalDate = &itemDate{Year: d.OriginalYear}
		}
	}
	return out
}

// albumDir maps an album to a directory Child, for the folder-based API.
func albumDir(a library.AlbumSummary, d *library.AlbumDetails) child {
	c := child{
		ID: albumID(a.ID), IsDir: true, Title: a.Title, Name: a.Title, Album: a.Title, Artist: a.AlbumArtist,
		Year: a.Year, CoverArt: coverArt(a.Artwork), Duration: seconds(a.DurationMS), Created: timestamp(a.AddedAt),
		AlbumID: albumID(a.ID), MediaType: "album",
	}
	if d != nil {
		c.PlayCount, c.Played, c.Starred, c.UserRating = d.PlayCount, timestamp(
			d.LastPlayed,
		), timestamp(
			d.StarredAt,
		), d.Rating
		if len(d.Artists) > 0 {
			c.ArtistID, c.Parent = artistID(d.Artists[0].ID), artistID(d.Artists[0].ID)
		}
		if len(d.Genres) > 0 {
			c.Genre = d.Genres[0]
		}
	}
	return c
}

func artist(a library.ArtistSummary, d *library.ArtistDetails) artistID3 {
	out := artistID3{
		ID: artistID(a.ID), Name: a.Name, CoverArt: coverArt(a.Artwork), AlbumCount: a.AlbumCount,
		SortName: a.SortName, Roles: []string{},
	}
	if out.CoverArt == "" {
		out.CoverArt = artistID(a.ID)
	}
	if a.AlbumCount > 0 {
		out.Roles = append(out.Roles, "albumartist")
	}
	if a.TrackCount > 0 {
		out.Roles = append(out.Roles, "artist")
	}
	if d != nil {
		out.Starred, out.UserRating = timestamp(d.StarredAt), d.Rating
	}
	return out
}

func artistV1Of(a library.ArtistSummary, d *library.ArtistDetails) artistV1 {
	x := artist(a, d)
	return artistV1{
		ID:         x.ID,
		Name:       x.Name,
		CoverArt:   x.CoverArt,
		AlbumCount: x.AlbumCount,
		Starred:    x.Starred,
		UserRating: x.UserRating,
	}
}

func playlistOf(p library.PlaylistSummary, owner string) playlist {
	return playlist{
		ID: playlistID(p.ID), Name: p.Name, Comment: p.Comment, Owner: owner, SongCount: p.TrackCount,
		Duration: seconds(p.DurationMS), Created: timestamp(p.CreatedAt), Changed: timestamp(p.UpdatedAt),
		CoverArt: coverArt(p.Artwork), ReadOnly: p.ReadOnly,
	}
}
