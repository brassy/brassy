package upnpcd

import (
	"context"
	"strings"

	"github.com/tallica/music-server/internal/stream"
)

// sourceMIMEs are the content types the scanner records for audio files.
var sourceMIMEs = []string{"audio/flac", "audio/mpeg", "audio/mp4", "audio/wav", "audio/aiff", "audio/ogg"}

// sourceProtocolInfo lists what the server can send, one protocolInfo per format.
func sourceProtocolInfo() string {
	infos := make([]string, len(sourceMIMEs))
	for i, m := range sourceMIMEs {
		infos[i] = stream.ProtocolInfo(m, false)
	}
	return strings.Join(infos, ",")
}

// cmHandlers implements ConnectionManager:1. The server only serves HTTP GET, so
// there is a single, implicit connection 0 (ConnectionManager:1, section 2.4).
func (s *Server) cmHandlers() map[string]handler {
	return map[string]handler{
		"GetProtocolInfo": func(context.Context, map[string]string) (map[string]string, error) {
			return map[string]string{"Source": sourceProtocolInfo(), "Sink": ""}, nil
		},
		"GetCurrentConnectionIDs": func(context.Context, map[string]string) (map[string]string, error) {
			return map[string]string{"ConnectionIDs": "0"}, nil
		},
		"GetCurrentConnectionInfo": func(_ context.Context, in map[string]string) (map[string]string, error) {
			if strings.TrimSpace(in["ConnectionID"]) != "0" {
				return nil, &upnpError{706, "Invalid connection reference"}
			}
			return map[string]string{
				"RcsID": "-1", "AVTransportID": "-1", "ProtocolInfo": "", "PeerConnectionManager": "",
				"PeerConnectionID": "-1", "Direction": "Output", "Status": "OK",
			}, nil
		},
	}
}
