package config

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/tallica/music-client/slim"
)

func TestLoadFirstRunCreatesMACAndPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "musicd-desktop", "config.json")
	c, changed, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("changed = false on first run")
	}
	if c.Port != DefaultPort {
		t.Errorf("port = %d, want %d", c.Port, DefaultPort)
	}
	mac := c.HardwareAddr()
	if len(mac) != 6 || mac[0]&0x01 != 0 || mac[0]&0x02 == 0 {
		t.Errorf("mac %q is not unicast and locally administered", c.MAC)
	}
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}

	again, changed, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed || again != c {
		t.Errorf("reload = %+v (changed %v), want %+v unchanged", again, changed, c)
	}
}

func TestApplyOverridesPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	c, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := c.Apply(Overrides{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080/", Name: "Desk", Port: 47801})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("changed = false")
	}
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080", Name: "Desk", MAC: c.MAC, Port: 47801}
	if got != want {
		t.Errorf("reload = %+v, want %+v", got, want)
	}

	changed, err = got.Apply(Overrides{Server: "  ", Name: ""})
	if err != nil || changed || got != want {
		t.Errorf("blank overrides: changed %v, err %v, config %+v", changed, err, got)
	}
}

func TestApplyRejectsBadValues(t *testing.T) {
	for _, o := range []Overrides{
		{HTTP: "192.168.1.10:8080"},
		{HTTP: "ftp://192.168.1.10"},
		{HTTP: "http://192.168.1.10:8080/app"},
		{Port: 70000},
		{Port: -1},
	} {
		c := Config{MAC: "02:00:00:00:00:01", Port: DefaultPort}
		before := c
		if _, err := c.Apply(o); err == nil {
			t.Errorf("Apply(%+v) = nil error", o)
		}
		if c != before {
			t.Errorf("Apply(%+v) changed the config to %+v", o, c)
		}
	}
}

func TestLoadBadFileIsAnError(t *testing.T) {
	for name, body := range map[string]string{
		"corrupt":     `{"mac": "02:00:00:00:00:01",`,
		"invalid mac": `{"mac": "not-a-mac", "port": 47800}`,
		"bad port":    `{"mac": "02:00:00:00:00:01", "port": 70000}`,
		"empty mac":   `{"mac": "", "port": 47800}`,
		"no mac":      `{"server": "192.168.1.10"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := Load(path); err == nil {
				t.Error("Load = nil error")
			}
			b, _ := os.ReadFile(path)
			if string(b) != body {
				t.Errorf("file rewritten to %q", b)
			}
		})
	}
}

// fakeDiscover answers with servers and records where it was asked.
type fakeDiscover struct {
	servers []slim.Server
	err     error
	calls   []netip.Addr
}

func (f *fakeDiscover) discover(_ context.Context, to netip.Addr) ([]slim.Server, error) {
	f.calls = append(f.calls, to)
	return f.servers, f.err
}

func TestResolve(t *testing.T) {
	addr := netip.MustParseAddr("192.168.1.10")
	found := []slim.Server{{Name: "musicd", Addr: addr, JSONPort: 8080}}

	tests := []struct {
		name       string
		in         Config
		servers    []slim.Server
		want       Config
		wantCalls  []netip.Addr
		wantChange bool
	}{
		{
			name:       "discovery",
			servers:    found,
			want:       Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"},
			wantCalls:  []netip.Addr{{}},
			wantChange: true,
		},
		{
			name:       "server only",
			in:         Config{Server: "192.168.1.10:3483"},
			servers:    found,
			want:       Config{Server: "192.168.1.10:3483", HTTP: "http://192.168.1.10:8080"},
			wantCalls:  []netip.Addr{addr},
			wantChange: true,
		},
		{
			name:       "http only",
			in:         Config{HTTP: "https://musicd.example:8443"},
			want:       Config{Server: "musicd.example", HTTP: "https://musicd.example:8443"},
			wantChange: true,
		},
		{
			name: "both saved",
			in:   Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"},
			want: Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeDiscover{servers: tt.servers}
			c := tt.in
			changed, err := c.Resolve(t.Context(), f.discover)
			if err != nil {
				t.Fatal(err)
			}
			if c != tt.want || changed != tt.wantChange {
				t.Errorf("got %+v (changed %v), want %+v (changed %v)", c, changed, tt.want, tt.wantChange)
			}
			if len(f.calls) != len(tt.wantCalls) || (len(f.calls) > 0 && f.calls[0] != tt.wantCalls[0]) {
				t.Errorf("discovery calls = %v, want %v", f.calls, tt.wantCalls)
			}
		})
	}
}

func TestResolveFailures(t *testing.T) {
	addr := netip.MustParseAddr("192.168.1.10")
	boom := errors.New("boom")
	tests := []struct {
		name string
		in   Config
		f    fakeDiscover
		is   error
	}{
		{name: "nothing found", f: fakeDiscover{}, is: ErrNoServer},
		{name: "discovery fails", f: fakeDiscover{err: boom}, is: boom},
		{name: "no HTTP port", f: fakeDiscover{servers: []slim.Server{{Addr: addr}}}},
		{name: "given server silent", in: Config{Server: "192.168.1.10"}, f: fakeDiscover{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.in
			_, err := c.Resolve(t.Context(), tt.f.discover)
			if err == nil {
				t.Fatal("Resolve = nil error")
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("err = %v, want %v", err, tt.is)
			}
			if tt.in.Server != "" && errors.Is(err, ErrNoServer) {
				t.Errorf("err = %v for a given server", err)
			}
			if c.HTTP != "" {
				t.Errorf("HTTP = %q after a failure", c.HTTP)
			}
		})
	}
}

func TestApplyNewServerDropsTheOldOnesOtherHalf(t *testing.T) {
	saved := Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080", MAC: "02:00:00:00:00:01", Port: DefaultPort}
	tests := []struct {
		name string
		o    Overrides
		want Config
	}{
		{"server", Overrides{Server: "192.168.1.11"}, Config{Server: "192.168.1.11"}},
		{"http", Overrides{HTTP: "http://192.168.1.11:8080"}, Config{HTTP: "http://192.168.1.11:8080"}},
		{"both", Overrides{Server: "192.168.1.11", HTTP: "http://192.168.1.11:9000"},
			Config{Server: "192.168.1.11", HTTP: "http://192.168.1.11:9000"}},
		{"same server", Overrides{Server: "192.168.1.10"}, Config{Server: saved.Server, HTTP: saved.HTTP}},
		{"same server, port", Overrides{Server: "192.168.1.10:3483"}, Config{Server: saved.Server, HTTP: saved.HTTP}},
		{"other port", Overrides{Server: "192.168.1.10:3484"}, Config{Server: "192.168.1.10:3484"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := saved
			if _, err := c.Apply(tt.o); err != nil {
				t.Fatal(err)
			}
			if c.Server != tt.want.Server || c.HTTP != tt.want.HTTP {
				t.Errorf("server %q, http %q; want %q, %q", c.Server, c.HTTP, tt.want.Server, tt.want.HTTP)
			}
		})
	}
}

func TestLockAllowsOneHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "musicd-desktop", "config.json")
	first, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if f, err := Lock(path); !errors.Is(err, ErrRunning) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("second Lock: err = %v, want ErrRunning", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Lock(path)
	if err != nil {
		t.Fatalf("Lock after release: %v", err)
	}
	_ = again.Close()
}
