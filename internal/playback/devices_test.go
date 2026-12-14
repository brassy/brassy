package playback

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/store"
)

// namedPlayer is a fake player with its own identity.
type namedPlayer struct {
	*fakePlayer
	info PlayerInfo
}

func (p *namedPlayer) Info() PlayerInfo { return p.info }

func player(id, name, driver, addr string) *namedPlayer {
	return &namedPlayer{
		fakePlayer: newFake(id, true),
		info:       PlayerInfo{ID: id, Name: name, Driver: driver, Address: addr},
	}
}

// visible returns the ids lists would show, by id.
func visible(r *Registry) map[string]Device {
	out := map[string]Device{}
	for _, d := range r.List() {
		if !d.Hidden {
			out[d.ID] = d
		}
	}
	return out
}

func TestTwins(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRegistry(db, nil, zerolog.Nop())
	upnp := player("uuid:wiim", "WiiM Pro Plus", "upnp", "192.168.1.20")
	slim := player("slimproto:02:00:00:00:00:01", "WiiM Player", "slimproto", "192.168.1.20")
	other := player("uuid:other", "Kitchen", "upnp", "192.168.1.21")
	r.Online(ctx, upnp)
	r.Online(ctx, other)
	if v := visible(r); len(v) != 2 {
		t.Fatalf("before the twin: %v", v)
	}

	// The Slimproto player at the same address becomes the one in use, under the
	// renderer's name.
	r.Online(ctx, slim)
	v := visible(r)
	if _, ok := v[slim.info.ID]; !ok || len(v) != 2 {
		t.Fatalf("visible: %v", v)
	}
	d := v[slim.info.ID]
	if d.Name != "WiiM Pro Plus" || len(d.Endpoints) != 2 || d.Settings.Twin != upnp.info.ID {
		t.Errorf("slimproto twin: %+v", d)
	}
	if h, _ := r.Get(upnp.info.ID); !h.Hidden {
		t.Error("the UPnP twin should be hidden")
	}
	// Coming back, the Slimproto player reports its model name again; it keeps the twin's.
	r.Offline(slim.info.ID, slim)
	r.Online(ctx, slim)
	if a, _ := r.Get(slim.info.ID); a.Name != "WiiM Pro Plus" {
		t.Errorf("name after reconnecting: %q", a.Name)
	}

	// Preferring UPnP swaps them; the preference and a rename apply to both.
	if _, err := r.Update(ctx, slim.info.ID, DevicePatch{PreferredDriver: ptr("upnp")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := visible(r)[upnp.info.ID]; !ok {
		t.Errorf("after preferring UPnP: %v", visible(r))
	}
	if _, err := r.Update(ctx, upnp.info.ID, DevicePatch{Name: ptr("Living Room")}); err != nil {
		t.Fatal(err)
	}
	if a, _ := r.Get(slim.info.ID); a.Name != "Living Room" || a.Settings.PreferredDriver != "upnp" {
		t.Errorf("twin after edits: %+v", a)
	}
	if _, err := r.Update(
		ctx,
		slim.info.ID,
		DevicePatch{PreferredDriver: ptr("chromecast")},
	); !errors.Is(
		err,
		ErrUnsupported,
	) {
		t.Errorf("unknown driver: %v", err)
	}

	// Right after the preferred twin goes offline it stays shown, as it may be
	// reconnecting; once the grace is over, the other stands in.
	r.Offline(upnp.info.ID, upnp)
	if _, ok := visible(r)[upnp.info.ID]; !ok {
		t.Errorf("during the grace: %v", visible(r))
	}
	r.mu.Lock()
	r.started = time.Now().Add(-twinStartGrace)
	r.devices[upnp.info.ID].offlineAt = time.Now().Add(-twinGrace)
	r.mu.Unlock()
	if _, ok := visible(r)[slim.info.ID]; !ok {
		t.Errorf("fallback: %v", visible(r))
	}
	r.Offline(slim.info.ID, slim)
	r.Offline(other.info.ID, other)

	// The link survives a restart, before the players are seen again.
	r2 := NewRegistry(db, nil, zerolog.Nop())
	if err := r2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	v = visible(r2)
	if _, ok := v[upnp.info.ID]; !ok || len(v) != 2 || v[upnp.info.ID].Name != "Living Room" {
		t.Errorf("after restart: %v", v)
	}
	// After a start, the preferred twin stays shown for longer than after going
	// offline, as players reconnect at their own pace (a WiiM's Squeezelite player
	// took 20 to 28 s).
	r2.Online(ctx, slim)
	r2.mu.Lock()
	r2.started = time.Now().Add(-twinGrace)
	r2.mu.Unlock()
	if _, ok := visible(r2)[upnp.info.ID]; !ok {
		t.Errorf("%v after the start: %v", twinGrace, visible(r2))
	}
	r2.mu.Lock()
	r2.started = time.Now().Add(-twinStartGrace)
	r2.mu.Unlock()
	if _, ok := visible(r2)[slim.info.ID]; !ok {
		t.Errorf("%v after the start: %v", twinStartGrace, visible(r2))
	}
	_ = db.Close()
}

func ptr[T any](v T) *T { return &v }
