// Package connectname finds the names of Spotify Connect receivers on the local network.
//
// For some receivers, such as a WiiM, Spotify's Web API sends the receiver's id as its name. The
// receiver's own ZeroConf endpoint, found over mDNS, answers getInfo with that id as deviceID and
// the name its owner sees in the Spotify app.
package connectname

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
	zlog "github.com/rs/zerolog/log"
)

const (
	// service is what Spotify Connect receivers announce over mDNS.
	service = "_spotify-connect._tcp"
	// browseTimeout bounds the mDNS browse.
	browseTimeout = 3 * time.Second
	// infoTimeout bounds each receiver's getInfo request.
	infoTimeout = 2 * time.Second
	// maxInfo caps a getInfo answer's body.
	maxInfo = 64 << 10
	// maxReceivers caps the receivers a browse keeps.
	maxReceivers = 32
	// minInterval is the least time between the starts of two lookups.
	minInterval = 2 * time.Minute
	// minIDLen is the shortest name taken as an id.
	minIDLen = 32
)

// IDLike says whether name looks like a device id rather than a name a person picked: at least
// 32 characters, all hex digits.
func IDLike(name string) bool {
	return len(name) >= minIDLen && strings.Trim(name, "0123456789abcdefABCDEF") == ""
}

// receiver is a Connect receiver the browse found.
type receiver struct {
	addr  net.IP
	port  int
	cpath string
}

// Resolver keeps the names it found, by lowercased device id, and looks them up in the
// background: one lookup at a time, at most one every two minutes.
type Resolver struct {
	ctx    context.Context
	browse func(context.Context) ([]receiver, error)
	client *http.Client
	now    func() time.Time
	// wg tracks the running lookup, which tests wait for.
	wg sync.WaitGroup

	mu      sync.Mutex
	names   map[string]string
	running bool
	last    time.Time
}

// New returns a resolver whose lookups stop when ctx is cancelled.
func New(ctx context.Context) *Resolver {
	return &Resolver{
		ctx:    ctx,
		browse: browseLAN,
		client: &http.Client{
			Timeout: infoTimeout,
			// A receiver answers on the LAN: no proxy, and no redirect to another address.
			Transport: &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now:   time.Now,
		names: map[string]string{},
	}
}

// Name returns the receiver's name for an id-like name, if a lookup found it, or name unchanged.
// An id-like name not found yet starts a lookup, unless one runs or the last started within two
// minutes; its result shows on a later call.
func (r *Resolver) Name(name string) string {
	if !IDLike(name) {
		return name
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if n, ok := r.names[strings.ToLower(name)]; ok {
		return n
	}
	now := r.now()
	if r.running || !r.last.IsZero() && now.Sub(r.last) < minInterval {
		return name
	}
	r.running, r.last = true, now
	r.wg.Add(1)
	go r.lookup()
	return name
}

// lookup browses for receivers, asks each for its info, and stores the names found.
func (r *Resolver) lookup() {
	defer r.wg.Done()
	defer func() {
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
	}()
	zlog.Debug().Msg("connectname: lookup started")
	recvs, err := r.browse(r.ctx)
	if err != nil {
		zlog.Debug().Err(err).Msg("connectname: browse failed")
		return
	}
	found := map[string]string{}
	for _, rc := range recvs {
		id, name, err := r.info(rc)
		if err != nil {
			zlog.Debug().Err(err).Msg("connectname: getInfo failed")
			continue
		}
		if id != "" && name != "" {
			found[strings.ToLower(id)] = name
		}
	}
	zlog.Debug().Int("receivers", len(recvs)).Int("names", len(found)).Msg("connectname: lookup done")
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, name := range found {
		r.names[id] = name
	}
}

// getInfo is the part of a receiver's getInfo answer that names it.
type getInfo struct {
	DeviceID   string `json:"deviceID"`
	RemoteName string `json:"remoteName"`
	Aliases    []struct {
		Name string `json:"name"`
		// IsGroup was seen as the string "true" or "false"; a JSON bool is taken too.
		IsGroup any `json:"isGroup"`
	} `json:"aliases"`
}

// info asks rc for its getInfo, and returns its device id and the name it goes by: remoteName,
// or else the first alias that isn't a group; "" when it has neither. An id-like name is no better
// than the id, and caching it would stop later lookups, so it is passed over.
func (r *Resolver) info(rc receiver) (id, name string, err error) {
	u := url.URL{
		Scheme:   "http",
		Host:     net.JoinHostPort(rc.addr.String(), strconv.Itoa(rc.port)),
		Path:     rc.cpath,
		RawQuery: "action=getInfo",
	}
	req, err := http.NewRequestWithContext(r.ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInfo+1))
	if err != nil {
		return "", "", err
	}
	if len(body) > maxInfo {
		return "", "", errors.New("answer too large")
	}
	var gi getInfo
	if err := json.Unmarshal(body, &gi); err != nil {
		return "", "", err
	}
	if gi.RemoteName != "" && !IDLike(gi.RemoteName) {
		return gi.DeviceID, gi.RemoteName, nil
	}
	for _, a := range gi.Aliases {
		if a.IsGroup != "true" && a.IsGroup != true && a.Name != "" && !IDLike(a.Name) {
			return gi.DeviceID, a.Name, nil
		}
	}
	return gi.DeviceID, "", nil
}

// browseLAN finds the Connect receivers that answer over IPv4 within browseTimeout.
func browseLAN(ctx context.Context) ([]receiver, error) {
	entries := make(chan *mdns.ServiceEntry, maxReceivers)
	err := mdns.QueryContext(ctx, &mdns.QueryParam{
		Service:             service,
		Domain:              "local",
		Timeout:             browseTimeout,
		Entries:             entries,
		WantUnicastResponse: true,
		DisableIPv6:         true,
		Logger:              log.New(io.Discard, "", 0),
	})
	close(entries)
	if err != nil {
		return nil, err
	}
	// The query has returned, so it no longer changes the entries.
	var recvs []receiver
	for e := range entries {
		if e.AddrV4 == nil || e.Port == 0 {
			continue
		}
		recvs = append(recvs, receiver{addr: e.AddrV4, port: e.Port, cpath: cpath(e.InfoFields)})
	}
	return recvs, nil
}

// cpath is the CPath TXT field, the path of the receiver's ZeroConf endpoint; "/" when missing.
func cpath(fields []string) string {
	for _, f := range fields {
		k, v, ok := strings.Cut(f, "=")
		if ok && strings.EqualFold(k, "CPath") && v != "" {
			if !strings.HasPrefix(v, "/") {
				v = "/" + v
			}
			return v
		}
	}
	return "/"
}
