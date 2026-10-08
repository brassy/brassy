package upnp

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tallica/music-server/internal/playback"
	"github.com/tallica/music-server/internal/stream"
)

// DIDL renders the DIDL-Lite metadata sent with SetAVTransportURI and
// SetNextAVTransportURI (ContentDirectory:1 specification, appendix B).
func DIDL(item playback.StreamItem) string {
	var b bytes.Buffer
	m := item.Meta
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"`)
	b.WriteString(` xmlns:dc="http://purl.org/dc/elements/1.1/"`)
	b.WriteString(` xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"`)
	b.WriteString(` xmlns:dlna="urn:schemas-dlna-org:metadata-1-0/">`)
	parent := "0"
	if m.AlbumID > 0 {
		parent = "al:" + strconv.FormatInt(m.AlbumID, 10)
	}
	fmt.Fprintf(&b, `<item id="t:%d" parentID="%s" restricted="1">`, item.TrackID, parent)
	elem(&b, "dc:title", m.Title)
	elem(&b, "dc:creator", m.Artist)
	elem(&b, "upnp:artist", m.Artist)
	if m.AlbumArtist != "" {
		fmt.Fprintf(&b, `<upnp:artist role="AlbumArtist">`)
		escape(&b, m.AlbumArtist)
		b.WriteString(`</upnp:artist>`)
	}
	elem(&b, "upnp:album", m.Album)
	elem(&b, "upnp:genre", m.Genre)
	if m.TrackNo > 0 {
		elem(&b, "upnp:originalTrackNumber", strconv.Itoa(m.TrackNo))
	}
	if m.Year > 0 {
		elem(&b, "dc:date", fmt.Sprintf("%04d-01-01", m.Year))
	}
	if m.ArtURL != "" {
		b.WriteString(`<upnp:albumArtURI dlna:profileID="JPEG_SM">`)
		escape(&b, m.ArtURL)
		b.WriteString(`</upnp:albumArtURI>`)
	}
	b.WriteString(`<upnp:class>object.item.audioItem.musicTrack</upnp:class>`)
	b.WriteString(`<res protocolInfo="`)
	escape(&b, stream.ProtocolInfo(item.MIME, false))
	b.WriteString(`"`)
	if item.Duration > 0 {
		fmt.Fprintf(&b, ` duration="%s"`, formatDIDLDuration(item.Duration))
	}
	if m.Size > 0 {
		fmt.Fprintf(&b, ` size="%d"`, m.Size)
	}
	if m.BitDepth > 0 {
		fmt.Fprintf(&b, ` bitsPerSample="%d"`, m.BitDepth)
	}
	if m.SampleRate > 0 {
		fmt.Fprintf(&b, ` sampleFrequency="%d"`, m.SampleRate)
	}
	if m.Channels > 0 {
		fmt.Fprintf(&b, ` nrAudioChannels="%d"`, m.Channels)
	}
	if m.Bitrate > 0 {
		// res@bitrate is in bytes per second.
		fmt.Fprintf(&b, ` bitrate="%d"`, m.Bitrate*1000/8)
	}
	b.WriteString(`>`)
	escape(&b, item.URL)
	b.WriteString(`</res></item></DIDL-Lite>`)
	return b.String()
}

func elem(b *bytes.Buffer, name, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, "<%s>", name)
	escape(b, value)
	fmt.Fprintf(b, "</%s>", name)
}

func escape(b *bytes.Buffer, s string) {
	_ = xml.EscapeText(b, []byte(s))
}

// formatDIDLDuration formats H+:MM:SS.FFF.
func formatDIDLDuration(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// formatTarget formats a REL_TIME seek target (H+:MM:SS).
func formatTarget(d time.Duration) string {
	s := int64(d / time.Second)
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

// parseUPnPDuration parses "H+:MM:SS[.F+]" or "H+:MM:SS.F0/F1". "NOT_IMPLEMENTED" and
// malformed values return 0.
func parseUPnPDuration(s string) time.Duration {
	var h, m int64
	var sec float64
	// The F0/F1 fraction form ("0:00:01.1/3") is approximated by dropping "/F1".
	main, _, _ := strings.Cut(strings.TrimSpace(s), "/")
	n, err := fmt.Sscanf(main, "%d:%d:%f", &h, &m, &sec)
	if err != nil || n != 3 || h < 0 || m < 0 || sec < 0 {
		return 0
	}
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec*float64(time.Second))
}
