package spotify

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rs/zerolog/log"
)

// Limits of the write routes, which are Spotify's.
const (
	// maxLibraryURIs is the most items one library change or check takes.
	maxLibraryURIs = 40
	// maxPlaylistURIs is the most items one request adds to a playlist.
	maxPlaylistURIs = 100
	// maxPlaylistName is the longest name a playlist may have, in characters.
	maxPlaylistName = 100
	// maxCoverBase64 is the longest playlist cover Spotify takes, in characters of base64 (256 KB).
	maxCoverBase64 = 256 << 10
	// maxCoverBody caps the body of a cover upload: the base64 and its JSON, with room to spare.
	maxCoverBody = 300 << 10
)

// reconnectMessage is what a write answers, as 409, while the sign-in lacks a scope it needs.
const reconnectMessage = "Reconnect Spotify to allow this"

// itemRef is a track, episode, album, artist or playlist, by its type and id.
type itemRef struct {
	kind, id string
}

func (i itemRef) uri() string { return "spotify:" + i.kind + ":" + i.id }

// parseItemURI reads spotify:<kind>:<id>, with a base62 id, for one of kinds. A legacy
// spotify:user:<id>:playlist:<id> is a playlist, in its canonical form. Liked Songs, local files
// and the other kinds are refused.
func parseItemURI(uri string, kinds ...string) (itemRef, bool) {
	parts := strings.Split(uri, ":")
	switch {
	case len(parts) == 3 && parts[0] == "spotify" && slices.Contains(kinds, parts[1]) && base62(parts[2]):
		return itemRef{parts[1], parts[2]}, true
	case len(parts) == 5 && slices.Contains(kinds, "playlist"):
		if ref, ok := parseContextURI(uri); ok && ref.kind == "playlist" {
			return itemRef(ref), true
		}
	}
	return itemRef{}, false
}

// parseItemURIs reads uris with parseItemURI, 1 to limit of them, and returns their canonical
// URIs with the parsed items. When it reports false it has answered 400.
func parseItemURIs(w http.ResponseWriter, uris []string, limit int, kinds ...string) ([]string, []itemRef, bool) {
	if len(uris) == 0 || len(uris) > limit {
		http.Error(w, "uris needs 1 to "+strconv.Itoa(limit)+" items", http.StatusBadRequest)
		return nil, nil, false
	}
	canonical := make([]string, len(uris))
	refs := make([]itemRef, len(uris))
	for i, u := range uris {
		ref, ok := parseItemURI(u, kinds...)
		if !ok {
			http.Error(w, "uris must be "+strings.Join(kinds, ", ")+" URIs", http.StatusBadRequest)
			return nil, nil, false
		}
		canonical[i], refs[i] = ref.uri(), ref
	}
	return canonical, refs, true
}

// libraryKinds are the types /me/library takes: tracks, albums and shows are saved, artists and
// playlists are followed.
var libraryKinds = []string{"track", "album", "show", "artist", "playlist"}

// libraryScopes are the scopes a change (or, with read, a check) of the items refs needs.
func libraryScopes(refs []itemRef, read bool) []string {
	var need []string
	for _, r := range refs {
		var s string
		switch {
		case r.kind == "artist" && read:
			s = "user-follow-read"
		case r.kind == "artist":
			s = "user-follow-modify"
		case r.kind == "playlist" && read:
			s = "playlist-read-private"
		case r.kind == "playlist":
			s = "playlist-modify-public"
		case read:
			s = "user-library-read"
		default:
			s = "user-library-modify"
		}
		if !slices.Contains(need, s) {
			need = append(need, s)
		}
	}
	return need
}

// playlistWriteScopes are what creating a playlist or adding to one needs.
var playlistWriteScopes = []string{"playlist-modify-private", "playlist-modify-public"}

// runWrite runs f against the Web API for a route that changes the library, or checks it, and
// reports whether f succeeded; otherwise it has answered. It answers as runWebAPI does, and 409
// reconnectMessage, with no Web API call, while the sign-in lacks a scope in need. It doesn't
// have the poller fetch the playback, which these routes don't change.
func (s *Service) runWrite(
	w http.ResponseWriter,
	r *http.Request,
	need []string,
	failed string,
	f func(context.Context, *webAPI) error,
) bool {
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return false
	}
	// The grant is read under the lock that hands out the token source, so both are of one
	// sign-in even when a reconnect lands meanwhile.
	s.mu.Lock()
	api, _, err := s.webAPILocked()
	granted := hasAllOf(s.settings.Account.Scopes, need...)
	s.mu.Unlock()
	if err != nil {
		s.webAPIError(w, r, err, failed)
		return false
	}
	if !granted {
		http.Error(w, reconnectMessage, http.StatusConflict)
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	if err := f(ctx, api); err != nil {
		s.webAPIError(w, r, err, failed)
		return false
	}
	return true
}

// queueRequest is the body of POST /desktop/spotify/queue.
type queueRequest struct {
	URI      string `json:"uri"`
	DeviceID string `json:"deviceId"`
}

// serveAddToQueue adds a track or episode to the end of the queue and answers 204, with
// runWrite's errors and 400 for another URI.
func (s *Service) serveAddToQueue(w http.ResponseWriter, r *http.Request) {
	var req queueRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ref, ok := parseItemURI(req.URI, "track", "episode")
	if !ok {
		http.Error(w, "uri must be a track or an episode URI", http.StatusBadRequest)
		return
	}
	device := strings.TrimSpace(req.DeviceID)
	if s.runWrite(w, r, nil, "Spotify didn't add it to the queue", func(ctx context.Context, a *webAPI) error {
		return a.AddToQueue(ctx, ref.uri(), device)
	}) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// urisRequest is the body of the routes that take a list of URIs.
type urisRequest struct {
	URIs []string `json:"uris"`
}

// serveLibrary saves tracks, albums and shows and follows artists and playlists, or with save false
// removes them, and answers 204, with runWrite's errors and 400 for a bad list.
func (s *Service) serveLibrary(save bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req urisRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		uris, refs, ok := parseItemURIs(w, req.URIs, maxLibraryURIs, libraryKinds...)
		if !ok {
			return
		}
		failed := "Spotify didn't change your library"
		if s.runWrite(w, r, libraryScopes(refs, false), failed, func(ctx context.Context, a *webAPI) error {
			if save {
				return a.Library(ctx, uris)
			}
			return a.Unlibrary(ctx, uris)
		}) {
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// containsView is GET /desktop/spotify/library/contains: Saved holds, for each URI asked, in
// order, whether the library has it.
type containsView struct {
	Saved []bool `json:"saved"`
}

// serveLibraryContains answers whether the library holds each of ?uris=, a comma list, with
// runWrite's errors and 400 for a bad list.
func (s *Service) serveLibraryContains(w http.ResponseWriter, r *http.Request) {
	list := r.URL.Query().Get("uris")
	var asked []string
	if list != "" {
		asked = strings.Split(list, ",")
	}
	uris, refs, ok := parseItemURIs(w, asked, maxLibraryURIs, libraryKinds...)
	if !ok {
		return
	}
	var saved []bool
	if s.runWrite(
		w,
		r,
		libraryScopes(refs, true),
		"Spotify didn't check your library",
		func(ctx context.Context, a *webAPI) (err error) {
			saved, err = a.LibraryContains(ctx, uris)
			return err
		},
	) {
		writeJSON(w, http.StatusOK, containsView{Saved: saved})
	}
}

// createPlaylistRequest is the body of POST /desktop/spotify/playlists. A playlist is private
// unless Public is set, where Spotify's own default is public.
type createPlaylistRequest struct {
	Name   string `json:"name"`
	Public bool   `json:"public"`
}

// serveCreatePlaylist makes an empty playlist and answers 201 with its URI and name, with
// runWrite's errors and 400 for a blank or over-long name.
func (s *Service) serveCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	var req createPlaylistRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := playlistName(w, req.Name)
	if !ok {
		return
	}
	var pl *PlaylistRef
	if s.runWrite(
		w,
		r,
		playlistWriteScopes,
		"Spotify didn't create the playlist",
		func(ctx context.Context, a *webAPI) (err error) {
			pl, err = a.CreatePlaylist(ctx, name, req.Public)
			return err
		},
	) {
		writeJSON(w, http.StatusCreated, pl)
	}
}

// serveAddPlaylistItems adds tracks and episodes to the end of the playlist {id} and answers 204,
// with runWrite's errors and 400 for a bad id or list.
func (s *Service) serveAddPlaylistItems(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	var req urisRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	uris, _, ok := parseItemURIs(w, req.URIs, maxPlaylistURIs, "track", "episode")
	if !ok {
		return
	}
	if s.runWrite(
		w,
		r,
		playlistWriteScopes,
		"Spotify didn't add to the playlist",
		func(ctx context.Context, a *webAPI) error {
			return a.AddPlaylistItems(ctx, id, uris)
		},
	) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// playlistID reads the {id} of a playlist route, or answers 400.
func playlistID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !base62(id) {
		http.Error(w, "the playlist id is not valid", http.StatusBadRequest)
		return "", false
	}
	return id, true
}

// playlistName trims the name of a playlist, or answers 400 when it is blank or over-long.
func playlistName(w http.ResponseWriter, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxPlaylistName {
		http.Error(w, "name needs 1 to "+strconv.Itoa(maxPlaylistName)+" characters", http.StatusBadRequest)
		return "", false
	}
	return name, true
}

// serveUpdatePlaylist reads PlaylistChanges as its body, changes the name, description or
// visibility of a playlist and answers 204, with runWrite's errors and 400 for a bad id, no
// field or a blank or over-long name.
func (s *Service) serveUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	var req PlaylistChanges
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.Description == nil && req.Public == nil {
		http.Error(w, "send a name, a description or public", http.StatusBadRequest)
		return
	}
	if req.Name != nil {
		name, ok := playlistName(w, *req.Name)
		if !ok {
			return
		}
		req.Name = &name
	}
	if s.runWrite(
		w,
		r,
		playlistWriteScopes,
		"Spotify didn't update the playlist",
		func(ctx context.Context, a *webAPI) error {
			return a.UpdatePlaylist(ctx, id, req)
		},
	) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// coverScopes are what uploading a playlist's cover needs.
var coverScopes = append(slices.Clone(playlistWriteScopes), "ugc-image-upload")

// coverRequest is the body of PUT /desktop/spotify/playlists/{id}/image.
type coverRequest struct {
	JPEGBase64 string `json:"jpegBase64"`
}

// serveUploadPlaylistCover replaces the cover of a playlist the account owns with a JPEG and
// answers 204, with runWrite's errors and 400 for a bad id, or for a cover that is over Spotify's
// limit, not base64 or not a JPEG, which it checks before any Web API call.
func (s *Service) serveUploadPlaylistCover(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	var req coverRequest
	if !decodeJSONUpTo(w, r, &req, maxCoverBody) {
		return
	}
	if len(req.JPEGBase64) > maxCoverBase64 {
		http.Error(w, "the cover is over "+strconv.Itoa(maxCoverBase64)+" characters of base64", http.StatusBadRequest)
		return
	}
	img, err := base64.StdEncoding.DecodeString(req.JPEGBase64)
	if err != nil {
		http.Error(w, "jpegBase64 is not base64", http.StatusBadRequest)
		return
	}
	if !bytes.HasPrefix(img, []byte{0xFF, 0xD8}) {
		http.Error(w, "the cover is not a JPEG", http.StatusBadRequest)
		return
	}
	// Sent re-encoded, so the line breaks base64 decoding skips don't reach Spotify.
	cover := base64.StdEncoding.EncodeToString(img)
	if s.runWrite(w, r, coverScopes, "Spotify didn't change the cover", func(ctx context.Context, a *webAPI) error {
		return a.UploadPlaylistCover(ctx, id, cover)
	}) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// stale is what an edit that sent a snapshot id answers, as 409, when Spotify takes it as refused
// for being out of date: it answers 400 or 409 then (to verify), and with the positions checked
// before, a 400 for a position is not expected.
var stale = &PlayerError{Reason: "PLAYLIST_CHANGED", Message: "The playlist changed, reload"}

// staleSnapshot is stale for a 400 or 409 answer to an edit that sent snapshotID, and err otherwise.
func staleSnapshot(err error, snapshotID string) error {
	var se *statusError
	if snapshotID != "" && errors.As(err, &se) &&
		(se.status == http.StatusBadRequest || se.status == http.StatusConflict) {
		// A 400 may have another cause, so Spotify's answer is kept in the log.
		log.Warn().Err(err).Msg("spotify: playlist edit refused with a snapshot id, taken as a stale list")
		return stale
	}
	return err
}

// snapshotView is the answer of an edit of a playlist's items: its new version.
type snapshotView struct {
	SnapshotID string `json:"snapshotId"`
}

// removeItemsRequest is the body of DELETE /desktop/spotify/playlists/{id}/items.
type removeItemsRequest struct {
	URIs       []string `json:"uris"`
	SnapshotID string   `json:"snapshotId"`
}

// serveRemovePlaylistItems removes tracks and episodes from a playlist and answers its new
// snapshot id, with runWrite's errors and 400 for a bad id or list.
func (s *Service) serveRemovePlaylistItems(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	var req removeItemsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	uris, _, ok := parseItemURIs(w, req.URIs, maxPlaylistURIs, "track", "episode")
	if !ok {
		return
	}
	var snapshot string
	if s.runWrite(
		w,
		r,
		playlistWriteScopes,
		"Spotify didn't remove from the playlist",
		func(ctx context.Context, a *webAPI) (err error) {
			snapshotID := strings.TrimSpace(req.SnapshotID)
			snapshot, err = a.RemovePlaylistItems(ctx, id, uris, snapshotID)
			return staleSnapshot(err, snapshotID)
		},
	) {
		writeJSON(w, http.StatusOK, snapshotView{snapshot})
	}
}

// reorderRequest is the body of PUT /desktop/spotify/playlists/{id}/items: the items from
// RangeStart, RangeLength of them (1 when left out), go before position InsertBefore.
type reorderRequest struct {
	RangeStart   *int   `json:"rangeStart"`
	InsertBefore *int   `json:"insertBefore"`
	RangeLength  int    `json:"rangeLength"`
	SnapshotID   string `json:"snapshotId"`
}

// serveReorderPlaylistItems moves items inside a playlist and answers its new snapshot id, with
// runWrite's errors and 400 for a bad id or a missing or negative position.
func (s *Service) serveReorderPlaylistItems(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	var req reorderRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RangeStart == nil || req.InsertBefore == nil || *req.RangeStart < 0 || *req.InsertBefore < 0 ||
		req.RangeLength < 0 {
		http.Error(
			w,
			"rangeStart and insertBefore need a position of 0 or more, and a rangeLength of 0 or more",
			http.StatusBadRequest,
		)
		return
	}
	var snapshot string
	if s.runWrite(
		w,
		r,
		playlistWriteScopes,
		"Spotify didn't reorder the playlist",
		func(ctx context.Context, a *webAPI) (err error) {
			snapshotID := strings.TrimSpace(req.SnapshotID)
			snapshot, err = a.ReorderPlaylistItems(
				ctx,
				id,
				*req.RangeStart,
				*req.InsertBefore,
				req.RangeLength,
				snapshotID,
			)
			return staleSnapshot(err, snapshotID)
		},
	) {
		writeJSON(w, http.StatusOK, snapshotView{snapshot})
	}
}
