package spotify

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// PlaylistRef names a playlist the account made.
type PlaylistRef struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

// CreatePlaylist makes an empty playlist of the account, public or private.
func (a *webAPI) CreatePlaylist(ctx context.Context, name string, public bool) (*PlaylistRef, error) {
	body := struct {
		Name   string `json:"name"`
		Public bool   `json:"public"`
	}{name, public}
	var pl PlaylistRef
	if _, err := a.do(ctx, http.MethodPost, "/me/playlists", nil, body, &pl); err != nil {
		return nil, err
	}
	if pl.URI == "" {
		return nil, errors.New("spotify: create playlist answered no URI")
	}
	return &pl, nil
}

// AddPlaylistItems adds the tracks and episodes in uris to the end of the playlist id.
func (a *webAPI) AddPlaylistItems(ctx context.Context, id string, uris []string) error {
	body := struct {
		URIs []string `json:"uris"`
	}{uris}
	_, err := a.do(ctx, http.MethodPost, "/playlists/"+url.PathEscape(id)+"/items", nil, body, nil)
	return err
}

// PlaylistChanges are the settings of a playlist to change: a nil field stays as it is, and an
// empty Description clears it.
type PlaylistChanges struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Public      *bool   `json:"public,omitempty"`
}

// UpdatePlaylist changes the name, description or visibility of the playlist id, which the
// account owns.
func (a *webAPI) UpdatePlaylist(ctx context.Context, id string, c PlaylistChanges) error {
	_, err := a.do(ctx, http.MethodPut, "/playlists/"+url.PathEscape(id), nil, c, nil)
	return err
}

// UploadPlaylistCover replaces the cover of the playlist id, which the account owns, with a JPEG
// given as its base64 text, which Spotify takes as the body (it answers 202).
func (a *webAPI) UploadPlaylistCover(ctx context.Context, id, jpegBase64 string) error {
	_, err := a.send(
		ctx,
		http.MethodPut,
		"/playlists/"+url.PathEscape(id)+"/images",
		nil,
		"image/jpeg",
		[]byte(jpegBase64),
		nil,
	)
	return err
}

// snapshotAnswer is what Spotify answers to a change of a playlist's items.
type snapshotAnswer struct {
	SnapshotID string `json:"snapshot_id"`
}

// RemovePlaylistItems removes the tracks and episodes in uris, by URI, from the playlist id (a
// URI the playlist holds twice may go once or both times: to verify), and returns its new
// snapshot id. With a snapshotID, Spotify removes from that version of the playlist.
func (a *webAPI) RemovePlaylistItems(ctx context.Context, id string, uris []string, snapshotID string) (string, error) {
	type item struct {
		URI string `json:"uri"`
	}
	body := struct {
		Items      []item `json:"items"`
		SnapshotID string `json:"snapshot_id,omitempty"`
	}{Items: make([]item, len(uris)), SnapshotID: snapshotID}
	for i, u := range uris {
		body.Items[i] = item{u}
	}
	var out snapshotAnswer
	if _, err := a.do(ctx, http.MethodDelete, "/playlists/"+url.PathEscape(id)+"/items", nil, body, &out); err != nil {
		return "", err
	}
	return out.SnapshotID, nil
}

// ReorderPlaylistItems moves the rangeLength items from rangeStart (0 sends none, which Spotify
// reads as 1) to before position insertBefore of the playlist id and returns its new snapshot id.
func (a *webAPI) ReorderPlaylistItems(
	ctx context.Context,
	id string,
	rangeStart, insertBefore, rangeLength int,
	snapshotID string,
) (string, error) {
	body := struct {
		RangeStart   int    `json:"range_start"`
		InsertBefore int    `json:"insert_before"`
		RangeLength  int    `json:"range_length,omitempty"`
		SnapshotID   string `json:"snapshot_id,omitempty"`
	}{rangeStart, insertBefore, rangeLength, snapshotID}
	var out snapshotAnswer
	if _, err := a.do(ctx, http.MethodPut, "/playlists/"+url.PathEscape(id)+"/items", nil, body, &out); err != nil {
		return "", err
	}
	return out.SnapshotID, nil
}
