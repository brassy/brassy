package playback

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/store"
)

// DeviceSettings are user preferences stored per device.
type DeviceSettings struct {
	CustomName      bool   `json:"customName,omitempty"`
	MaxVolume       int    `json:"maxVolume,omitempty"`
	PreferredDriver string `json:"preferredDriver,omitempty"`
	// Twin is the same physical player reached through another driver, such as a
	// WiiM's UPnP renderer and its Squeezelite (Slimproto) player.
	Twin string `json:"twin,omitempty"`
	// Volume is the last volume of a player whose volume Brassy applies itself
	// (Slimproto), restored when it connects again.
	Volume *int `json:"volume,omitempty"`
	// Delivered is how far the last stream sent to a Slimproto player got, to
	// continue it after a restart.
	Delivered *Delivered `json:"delivered,omitempty"`
}

// Delivered is how far a stream sent to a player got.
type Delivered struct {
	TrackID  int64 `json:"trackId"`
	End      int64 `json:"end"` // the file offset after the last byte sent
	Complete bool  `json:"complete"`
}

// Endpoint is one driver through which a physical player can be reached.
type Endpoint struct {
	ID     string `json:"id"`
	Driver string `json:"driver"`
	Online bool   `json:"online"`
}

// DefaultTwinDriver is the driver used for a player reachable through two, unless
// the user picks another: Slimproto, where Brassy starts each next track itself.
const DefaultTwinDriver = "slimproto"

// Device is a known player, online or not.
type Device struct {
	PlayerInfo
	Online       bool           `json:"online"`
	LastSeen     int64          `json:"lastSeen"`
	Capabilities Capabilities   `json:"capabilities"`
	Profile      string         `json:"profile,omitempty"`
	Settings     DeviceSettings `json:"settings"`
	// Hidden marks the twin that is not in use; lists show one entry per physical player.
	Hidden bool `json:"hidden,omitempty"`
	// Endpoints lists the drivers a player with a twin can be reached through.
	Endpoints []Endpoint `json:"endpoints,omitempty"`
}

type deviceEntry struct {
	dev       Device
	player    Player
	offlineAt time.Time // when it last went offline
}

// twinGrace is how long the preferred twin stays the one shown after it went
// offline, before the other twin stands in. twinStartGrace is the same after Brassy
// starts, when players reconnect at their own pace: a WiiM Pro Plus's Squeezelite
// player connected 20 to 28 s after Brassy started, well after its UPnP renderer
// was found.
var (
	twinGrace      = 8 * time.Second
	twinStartGrace = 45 * time.Second
)

// Registry aggregates the players discovered by all drivers.
type Registry struct {
	db  *store.DB
	bus *events.Bus
	log zerolog.Logger

	started     time.Time
	mu          sync.RWMutex
	devices     map[string]*deviceEntry
	listeners   []func(id string, p Player)
	discoverers []func(ctx context.Context)
}

// NewRegistry creates a registry.
func NewRegistry(db *store.DB, bus *events.Bus, log zerolog.Logger) *Registry {
	r := &Registry{
		db: db, bus: bus, log: log.With().Str("component", "devices").Logger(),
		devices: map[string]*deviceEntry{}, started: time.Now(),
	}
	// When the grace after starting ends, twins whose preferred one has not come
	// back show the other one.
	time.AfterFunc(twinStartGrace, r.publishTwins)
	return r
}

// Load reads previously seen devices from the database; they start offline.
func (r *Registry) Load(ctx context.Context) error {
	rows, err := r.db.R.QueryContext(ctx, `SELECT id, name, driver, IFNULL(model, ''), IFNULL(manufacturer, ''),
		IFNULL(profile, ''), last_seen, IFNULL(settings, '') FROM device`)
	if err != nil {
		return err
	}
	defer rows.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	for rows.Next() {
		var d Device
		var settings string
		if err := rows.Scan(
			&d.ID,
			&d.Name,
			&d.Driver,
			&d.Model,
			&d.Manufacturer,
			&d.Profile,
			&d.LastSeen,
			&settings,
		); err != nil {
			return err
		}
		if settings != "" {
			_ = json.Unmarshal([]byte(settings), &d.Settings)
		}
		r.devices[d.ID] = &deviceEntry{dev: d}
	}
	return rows.Err()
}

// OnChange registers a callback for players coming online (p != nil) or going offline (p == nil).
func (r *Registry) OnChange(fn func(id string, p Player)) {
	r.mu.Lock()
	r.listeners = append(r.listeners, fn)
	r.mu.Unlock()
}

// AddDiscoverer registers a driver hook run by Discover.
func (r *Registry) AddDiscoverer(fn func(ctx context.Context)) {
	r.mu.Lock()
	r.discoverers = append(r.discoverers, fn)
	r.mu.Unlock()
}

// Discover asks every driver to search for players now.
func (r *Registry) Discover(ctx context.Context) {
	r.mu.RLock()
	ds := append([]func(context.Context){}, r.discoverers...)
	r.mu.RUnlock()
	for _, d := range ds {
		go d(ctx)
	}
}

// Online registers a player (or refreshes it) and persists the device.
func (r *Registry) Online(ctx context.Context, p Player) {
	info := p.Info()
	r.mu.Lock()
	e, known := r.devices[info.ID]
	if !known {
		e = &deviceEntry{}
		r.devices[info.ID] = e
	}
	wasOnline := e.dev.Online && e.player == p
	name := info.Name
	if e.dev.Settings.CustomName && e.dev.Name != "" {
		name = e.dev.Name
	}
	settings := e.dev.Settings
	profile := e.dev.Profile
	e.dev = Device{
		PlayerInfo: info, Online: true, LastSeen: time.Now().Unix(), Capabilities: p.Capabilities(),
		Profile: profile, Settings: settings,
	}
	e.dev.Name = name
	old := e.player
	e.player = p
	linked := r.linkTwin(e)
	dev := e.dev
	view := r.view(e)
	var twinView *Device
	if t := r.twinOf(e); t != nil {
		v := r.view(t)
		twinView = &v
	}
	listeners := append([]func(string, Player){}, r.listeners...)
	r.mu.Unlock()

	if err := r.persist(ctx, dev); err != nil {
		r.log.Warn().Err(err).Str("device", dev.ID).Msg("persist device")
	}
	if linked != nil {
		if err := r.persist(ctx, linked.dev); err != nil {
			r.log.Warn().Err(err).Str("device", linked.dev.ID).Msg("persist device")
		}
	}
	if wasOnline {
		return
	}
	if old != nil && old != p {
		_ = old.Close()
	}
	r.log.Info().Str("device", dev.ID).Str("name", dev.Name).Str("driver", dev.Driver).Msg("player online")
	for _, fn := range listeners {
		fn(dev.ID, p)
	}
	r.publish(events.DeviceOnline, view)
	if twinView != nil {
		// Which twin is in use can change when one comes online.
		r.publish(events.DeviceUpdated, *twinView)
	}
}

// Offline marks a player as gone. Only the given player instance is removed, so a
// late Offline from a replaced connection does not take down its successor.
func (r *Registry) Offline(id string, p Player) {
	r.mu.Lock()
	e, ok := r.devices[id]
	if !ok || !e.dev.Online || (p != nil && e.player != p) {
		r.mu.Unlock()
		return
	}
	e.dev.Online = false
	e.player = nil
	e.offlineAt = time.Now()
	if r.twinOf(e) != nil {
		time.AfterFunc(twinGrace, r.publishTwins)
	}
	dev := r.view(e)
	var twinView *Device
	if t := r.twinOf(e); t != nil {
		v := r.view(t)
		twinView = &v
	}
	listeners := append([]func(string, Player){}, r.listeners...)
	r.mu.Unlock()
	r.log.Info().Str("device", id).Msg("player offline")
	for _, fn := range listeners {
		fn(id, nil)
	}
	r.publish(events.DeviceOffline, dev)
	if twinView != nil {
		r.publish(events.DeviceUpdated, *twinView)
	}
}

func (r *Registry) publish(typ string, d Device) {
	if r.bus != nil {
		r.bus.Publish(events.Event{Type: typ, Data: d, Device: d.ID})
	}
}

func (r *Registry) persist(ctx context.Context, d Device) error {
	settings, _ := json.Marshal(d.Settings)
	_, err := r.db.W.ExecContext(
		ctx,
		`INSERT INTO device(id, name, driver, model, manufacturer, profile, last_seen, settings)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, driver = excluded.driver, model = excluded.model,
		manufacturer = excluded.manufacturer, profile = excluded.profile, last_seen = excluded.last_seen,
		settings = excluded.settings`,
		d.ID,
		d.Name,
		d.Driver,
		d.Model,
		d.Manufacturer,
		nullString(d.Profile),
		d.LastSeen,
		string(settings),
	)
	return err
}

// Ensure creates a device row for a player that has not been seen yet (used for
// browser players before their first connection).
func (r *Registry) Ensure(ctx context.Context, info PlayerInfo) error {
	r.mu.Lock()
	if _, ok := r.devices[info.ID]; ok {
		r.mu.Unlock()
		return nil
	}
	d := Device{PlayerInfo: info, LastSeen: time.Now().Unix()}
	r.devices[info.ID] = &deviceEntry{dev: d}
	r.mu.Unlock()
	return r.persist(ctx, d)
}

// List returns all devices, online first, then by name. Offline browser players are omitted.
func (r *Registry) List() []Device {
	r.mu.RLock()
	out := make([]Device, 0, len(r.devices))
	for _, e := range r.devices {
		if e.dev.Driver == "browser" && !e.dev.Online {
			continue
		}
		out = append(out, r.view(e))
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Get returns one device.
func (r *Registry) Get(id string) (Device, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.devices[id]
	if !ok {
		return Device{}, false
	}
	return r.view(e), true
}

// Player returns the online player for id, or nil.
func (r *Registry) Player(id string) Player {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if e, ok := r.devices[id]; ok {
		return e.player
	}
	return nil
}

// DevicePatch is a partial device update.
type DevicePatch struct {
	Name            *string `json:"name"`
	Profile         *string `json:"profile"`
	PreferredDriver *string `json:"preferredDriver"`
	MaxVolume       *int    `json:"maxVolume"`
}

// Update applies a user edit.
func (r *Registry) Update(ctx context.Context, id string, p DevicePatch) (Device, error) {
	r.mu.Lock()
	e, ok := r.devices[id]
	if !ok {
		r.mu.Unlock()
		return Device{}, fmt.Errorf("%w: %s", ErrNoDevice, id)
	}
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		e.dev.Settings.CustomName = name != ""
		if name != "" {
			e.dev.Name = name
		} else if e.player != nil {
			e.dev.Name = e.player.Info().Name
		}
	}
	if p.Profile != nil {
		e.dev.Profile = *p.Profile
	}
	if p.PreferredDriver != nil {
		if *p.PreferredDriver != "" && !twinDrivers[*p.PreferredDriver] {
			r.mu.Unlock()
			return Device{}, fmt.Errorf("%w: preferred driver %q", ErrUnsupported, *p.PreferredDriver)
		}
		e.dev.Settings.PreferredDriver = *p.PreferredDriver
	}
	if p.MaxVolume != nil {
		e.dev.Settings.MaxVolume = max(0, min(100, *p.MaxVolume))
	}
	// A name and the driver preference belong to the physical player: both twins.
	t := r.twinOf(e)
	if t != nil {
		if p.Name != nil {
			t.dev.Name, t.dev.Settings.CustomName = e.dev.Name, e.dev.Settings.CustomName
		}
		t.dev.Settings.PreferredDriver = e.dev.Settings.PreferredDriver
	}
	dev, view := e.dev, r.view(e)
	var twin, twinView Device
	if t != nil {
		twin, twinView = t.dev, r.view(t)
	}
	r.mu.Unlock()
	if err := r.persist(ctx, dev); err != nil {
		return Device{}, err
	}
	r.publish(events.DeviceUpdated, view)
	if t != nil {
		if err := r.persist(ctx, twin); err != nil {
			return Device{}, err
		}
		r.publish(events.DeviceUpdated, twinView)
	}
	return view, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// lookupDeviceRow reports whether a device row exists.
func lookupDeviceRow(ctx context.Context, q store.Querier, id string) (bool, error) {
	var x int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM device WHERE id = ?`, id).Scan(&x)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// twinDrivers are the drivers whose players can be the same physical device.
var twinDrivers = map[string]bool{"upnp": true, "slimproto": true}

// linkTwin links e with another online player at the same address through the other
// driver. It returns the twin to persist, or nil. Called with r.mu held.
func (r *Registry) linkTwin(e *deviceEntry) *deviceEntry {
	d := e.dev
	if d.Address == "" || !twinDrivers[d.Driver] {
		return nil
	}
	for id, o := range r.devices {
		if id == d.ID || !o.dev.Online || o.dev.Address != d.Address || o.dev.Driver == d.Driver ||
			!twinDrivers[o.dev.Driver] {
			continue
		}
		linked := e.dev.Settings.Twin == id && o.dev.Settings.Twin == d.ID
		if !linked {
			e.dev.Settings.Twin, o.dev.Settings.Twin = id, d.ID
			if o.dev.Settings.PreferredDriver != "" {
				e.dev.Settings.PreferredDriver = o.dev.Settings.PreferredDriver
			}
			r.log.Info().Str("device", d.ID).Str("twin", id).Msg("linked players at the same address")
		}
		// Both carry the UPnP renderer's name, which is the streamer's own; a player
		// coming back online reports its model name again.
		upnp, slim := e, o
		if d.Driver != "upnp" {
			upnp, slim = o, e
		}
		renamed := !slim.dev.Settings.CustomName && slim.dev.Name != upnp.dev.Name
		if renamed {
			slim.dev.Name = upnp.dev.Name
		}
		if linked && !renamed {
			return nil
		}
		return o
	}
	return nil
}

// view is a device as lists show it: with its endpoints, and hidden when its twin
// is the one in use. Called with r.mu held.
func (r *Registry) view(e *deviceEntry) Device {
	d := e.dev
	t, ok := r.devices[d.Settings.Twin]
	if !ok || t.dev.Settings.Twin != d.ID {
		return d
	}
	d.Endpoints = []Endpoint{
		{ID: d.ID, Driver: d.Driver, Online: d.Online},
		{ID: t.dev.ID, Driver: t.dev.Driver, Online: t.dev.Online},
	}
	d.Hidden = r.visibleTwin(e, t) != d.ID
	return d
}

// visibleTwin picks which of two twins is in use: the preferred driver when it is
// online, else whichever is online, else the preferred one.
func (r *Registry) visibleTwin(a, b *deviceEntry) string {
	pref := a.dev.Settings.PreferredDriver
	if pref == "" {
		pref = b.dev.Settings.PreferredDriver
	}
	if pref == "" {
		pref = DefaultTwinDriver
	}
	preferred, other := a, b
	if b.dev.Driver == pref {
		preferred, other = b, a
	}
	switch {
	case preferred.dev.Online:
		return preferred.dev.ID
	case other.dev.Online && !r.inGrace(preferred):
		return other.dev.ID
	}
	return preferred.dev.ID
}

// inGrace reports whether a player that is offline may still come back soon: it
// went offline less than twinGrace ago, or has not been seen since Brassy started
// less than twinStartGrace ago. Called with r.mu held.
func (r *Registry) inGrace(e *deviceEntry) bool {
	if e.offlineAt.After(r.started) {
		return time.Since(e.offlineAt) < twinGrace
	}
	return time.Since(r.started) < twinStartGrace
}

// publishTwins sends the current view of every player with a twin, after a grace
// period ends and which twin is shown may have changed.
func (r *Registry) publishTwins() {
	r.mu.RLock()
	var views []Device
	for _, e := range r.devices {
		if r.twinOf(e) != nil {
			views = append(views, r.view(e))
		}
	}
	r.mu.RUnlock()
	for _, v := range views {
		r.publish(events.DeviceUpdated, v)
	}
}

// twinOf returns the linked twin's entry, or nil. Called with r.mu held.
func (r *Registry) twinOf(e *deviceEntry) *deviceEntry {
	t, ok := r.devices[e.dev.Settings.Twin]
	if !ok || t.dev.Settings.Twin != e.dev.ID {
		return nil
	}
	return t
}

// SavedVolume returns the volume last saved for a player, if any.
func (r *Registry) SavedVolume(id string) (int, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if e, ok := r.devices[id]; ok && e.dev.Settings.Volume != nil {
		return *e.dev.Settings.Volume, true
	}
	return 0, false
}

// SaveVolume remembers a player's volume, for drivers that apply it themselves.
func (r *Registry) SaveVolume(ctx context.Context, id string, pct int) error {
	r.mu.Lock()
	e, ok := r.devices[id]
	if !ok {
		r.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNoDevice, id)
	}
	if e.dev.Settings.Volume != nil && *e.dev.Settings.Volume == pct {
		r.mu.Unlock()
		return nil
	}
	e.dev.Settings.Volume = &pct
	dev := e.dev
	r.mu.Unlock()
	return r.persist(ctx, dev)
}

// LastDelivered returns how far the last stream sent to a player got, if saved.
func (r *Registry) LastDelivered(id string) (Delivered, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if e, ok := r.devices[id]; ok && e.dev.Settings.Delivered != nil {
		return *e.dev.Settings.Delivered, true
	}
	return Delivered{}, false
}

// SaveDelivered remembers how far the last stream sent to the player at addr through
// driver got. Streams to other addresses (or players of other drivers) are ignored.
func (r *Registry) SaveDelivered(ctx context.Context, addr, driver string, d Delivered) error {
	r.mu.Lock()
	var e *deviceEntry
	for _, x := range r.devices {
		// Not only online players: at shutdown the player's connection may close
		// before the stream it was fetching reports how far it got.
		if x.dev.Driver == driver && x.dev.Address != "" && x.dev.Address == addr {
			e = x
			break
		}
	}
	if e == nil {
		r.mu.Unlock()
		return nil
	}
	e.dev.Settings.Delivered = &d
	dev := e.dev
	r.mu.Unlock()
	return r.persist(ctx, dev)
}
