// Package library is the read side of the music library. It is shared by the
// REST API, OpenSubsonic and the UPnP ContentDirectory, which only map its
// results to their own formats.
package library

import (
	"errors"
	"regexp"
)

// DiscFolder matches disc subfolders such as "CD1" or "Disc 2"; the second group is the number.
var DiscFolder = regexp.MustCompile(`(?i)^(cd|disc|disk)\s*(\d+)`)

// ErrNotFound is returned when an entity does not exist.
var ErrNotFound = errors.New("not found")

// ErrInvalid is returned for requests that cannot be carried out as given, such as
// an empty playlist name or an unknown track.
var ErrInvalid = errors.New("invalid request")

// ErrReadOnly is returned when changing a playlist imported from an m3u file.
var ErrReadOnly = errors.New("read-only")

// Page is a cursor-paginated list.
type Page[T any] struct {
	Items []T     `json:"items"`
	Next  *string `json:"next"`
	Total int     `json:"total"`
}

// ArtistRef is a minimal artist reference.
type ArtistRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Artwork describes an image and its accent colour.
type Artwork struct {
	ID    int64  `json:"id"`
	Color string `json:"color,omitempty"`
	// Version identifies the image bytes; clients add it to the URL so a reused id never serves a stale image.
	Version string `json:"version,omitempty"`
}

// AlbumSummary is an album in a list.
type AlbumSummary struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	AlbumArtist string   `json:"albumArtist"`
	Year        int      `json:"year,omitempty"`
	Compilation bool     `json:"compilation"`
	TrackCount  int      `json:"trackCount"`
	DiscCount   int      `json:"discCount"`
	DurationMS  int64    `json:"durationMs"`
	BestFormat  string   `json:"bestFormat,omitempty"`
	AddedAt     int64    `json:"addedAt"`
	Artwork     *Artwork `json:"artwork,omitempty"`
	StarredAt   int64    `json:"starredAt,omitempty"` // Unix seconds; absent when not starred
	Rating      int      `json:"rating,omitempty"`    // 1–5; absent when not rated
	InArchive   bool     `json:"inArchive,omitempty"` // its files are stored in a zip archive
}

// Album is an album with its tracks grouped by disc.
type Album struct {
	AlbumSummary
	OriginalYear int         `json:"originalYear,omitempty"`
	MBID         string      `json:"mbid,omitempty"`
	Artists      []ArtistRef `json:"artists"`
	Genres       []Genre     `json:"genres"`
	Discs        []Disc      `json:"discs"`
	// Folders are where the album's files are: usually one folder or zip archive,
	// with disc subfolders ("CD1", "CD2") counted as their parent.
	Folders   []AlbumFolder `json:"folders"`
	SizeBytes int64         `json:"sizeBytes"`
	FileCount int           `json:"fileCount"`
}

// AlbumFolder is a folder, or zip archive, that holds an album's files.
type AlbumFolder struct {
	RootID   int64  `json:"rootId"`
	RootName string `json:"rootName"`
	// Dir is relative to the music folder, with forward slashes; "" is the music folder itself.
	Dir string `json:"dir"`
	// Path is the folder's absolute path on the server.
	Path string `json:"path"`
}

// Disc is one disc of an album.
type Disc struct {
	Number int     `json:"number"`
	Tracks []Track `json:"tracks"`
}

// Track is a track with its technical metadata.
type Track struct {
	ID          int64       `json:"id"`
	Title       string      `json:"title"`
	Artist      string      `json:"artist"`
	Artists     []ArtistRef `json:"artists,omitempty"`
	AlbumID     int64       `json:"albumId,omitempty"`
	Album       string      `json:"album"`
	AlbumArtist string      `json:"albumArtist"`
	TrackNo     int         `json:"trackNo,omitempty"`
	DiscNo      int         `json:"discNo,omitempty"`
	Year        int         `json:"year,omitempty"`
	DurationMS  int64       `json:"durationMs"`
	Codec       string      `json:"codec"`
	Container   string      `json:"container"`
	MIME        string      `json:"mime"`
	SampleRate  int         `json:"sampleRate,omitempty"`
	BitDepth    int         `json:"bitDepth,omitempty"`
	Channels    int         `json:"channels,omitempty"`
	Bitrate     int         `json:"bitrate,omitempty"`
	Lossless    bool        `json:"lossless"`
	Size        int64       `json:"size"`
	Artwork     *Artwork    `json:"artwork,omitempty"`
	RGTrackGain *float64    `json:"rgTrackGain,omitempty"`
	RGAlbumGain *float64    `json:"rgAlbumGain,omitempty"`
	RGTrackPeak *float64    `json:"rgTrackPeak,omitempty"`
	RGAlbumPeak *float64    `json:"rgAlbumPeak,omitempty"`
	MBID        string      `json:"mbid,omitempty"`
	RelPath     string      `json:"relPath,omitempty"`
	Genres      []string    `json:"genres,omitempty"`
	StarredAt   int64       `json:"starredAt,omitempty"`
	Rating      int         `json:"rating,omitempty"`
	PlayCount   int64       `json:"playCount,omitempty"`
	// Path and FileModifiedAt are only set for a single track (GET /tracks/{id}):
	// the absolute path on the server and the file's modification time.
	Path           string `json:"path,omitempty"`
	FileModifiedAt int64  `json:"fileModifiedAt,omitempty"`
}

// ArtistSummary is an artist in a list.
type ArtistSummary struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	SortName   string   `json:"sortName"`
	AlbumCount int      `json:"albumCount"`
	TrackCount int      `json:"trackCount"`
	Artwork    *Artwork `json:"artwork,omitempty"`
	StarredAt  int64    `json:"starredAt,omitempty"`
	Rating     int      `json:"rating,omitempty"`
}

// Artist is an artist with their albums, grouped.
type Artist struct {
	ArtistSummary
	Albums       []AlbumSummary `json:"albums"`
	Compilations []AlbumSummary `json:"compilations"`
	AppearsOn    []AlbumSummary `json:"appearsOn"`
}

// Genre is a genre with counts.
type Genre struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"albumCount,omitempty"`
	TrackCount int    `json:"trackCount,omitempty"`
}

// Decade is a decade with the number of albums from it.
type Decade struct {
	Year       int `json:"year"` // first year of the decade, e.g. 1990
	AlbumCount int `json:"albumCount"`
}

// PlaylistSummary is a playlist without its tracks.
type PlaylistSummary struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Comment    string   `json:"comment,omitempty"`
	ReadOnly   bool     `json:"readOnly"` // imported from an m3u file in a music folder
	TrackCount int      `json:"trackCount"`
	DurationMS int64    `json:"durationMs"`
	CreatedAt  int64    `json:"createdAt"`
	UpdatedAt  int64    `json:"updatedAt"`
	Artwork    *Artwork `json:"artwork,omitempty"` // the first track's
}

// Playlist is a playlist with its tracks in order.
type Playlist struct {
	PlaylistSummary
	Tracks []Track `json:"tracks"`
}

// FolderEntry is a sub-folder in a folder listing.
type FolderEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	TrackCount int    `json:"trackCount"`
}

// Folder is a folder listing. Paths look like "<rootId>/<relative dir>"; the empty path lists the roots.
type Folder struct {
	Path    string        `json:"path"`
	Name    string        `json:"name"`
	Parent  *string       `json:"parent"`
	Folders []FolderEntry `json:"folders"`
	Tracks  []Track       `json:"tracks"`
	Artwork *Artwork      `json:"artwork,omitempty"`
}

// SearchResult groups search hits by type.
type SearchResult struct {
	Artists []ArtistSummary `json:"artists"`
	Albums  []AlbumSummary  `json:"albums"`
	Tracks  []Track         `json:"tracks"`
}

// Stats summarises the library.
type Stats struct {
	Tracks     int   `json:"tracks"`
	Albums     int   `json:"albums"`
	Artists    int   `json:"artists"`
	Genres     int   `json:"genres"`
	DurationMS int64 `json:"durationMs"`
	SizeBytes  int64 `json:"sizeBytes"`
	UpdateID   int64 `json:"updateId"`
	LastScanAt int64 `json:"lastScanAt,omitempty"`
}

// TrackFile is what the stream service needs to serve a track.
type TrackFile struct {
	ID        int64
	Path      string
	MIME      string
	Size      int64
	MTime     int64
	Codec     string
	Container string
}
