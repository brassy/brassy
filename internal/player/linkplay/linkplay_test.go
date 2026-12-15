package linkplay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient(t *testing.T) {
	var vol string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch cmd := r.URL.Query().Get("command"); {
		case cmd == "getStatusEx":
			_, _ = w.Write(
				[]byte(`{"DeviceName":"Living Room","firmware":"Linkplay.0.0","project":"WiiM_Pro","uuid":"00000000"}`),
			)
		case cmd == "getPlayerStatus":
			_, _ = w.Write(
				[]byte(
					`{"type":"0","mode":"31","status":"play","vol":"35","mute":"0","Title":"48656c6c6f","curpos":"1000","totlen":"200000"}`,
				),
			)
		case strings.HasPrefix(cmd, "setPlayerCmd:vol:"):
			vol = strings.TrimPrefix(cmd, "setPlayerCmd:vol:")
			_, _ = w.Write([]byte("OK"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(strings.TrimPrefix(srv.URL, "http://"))
	ctx := context.Background()
	info, err := c.StatusEx(ctx)
	if err != nil || info.Name != "Living Room" || info.Project != "WiiM_Pro" {
		t.Fatalf("StatusEx = %+v, %v", info, err)
	}
	st, err := c.PlayerStatus(ctx)
	if err != nil || st.Volume != 35 || st.Title != "Hello" || st.OtherSource() != "Spotify Connect" {
		t.Fatalf("PlayerStatus = %+v, %v", st, err)
	}
	if err := c.SetVolume(ctx, 42); err != nil || vol != "42" {
		t.Fatalf("SetVolume: %v %q", err, vol)
	}
	if !Matches("Linkplay Technology Inc.", "") || !Matches("", "WiiM Pro") || Matches("Acme", "Box") {
		t.Error("Matches")
	}
}
