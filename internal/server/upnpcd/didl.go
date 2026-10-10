package upnpcd

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// UPnP classes used for objects (ContentDirectory:1, appendix C).
const (
	classContainer = "object.container"
	classFolder    = "object.container.storageFolder"
	classAlbum     = "object.container.album.musicAlbum"
	classArtist    = "object.container.person.musicArtist"
	classGenre     = "object.container.genre.musicGenre"
	classTrack     = "object.item.audioItem.musicTrack"
	classPlaylist  = "object.container.playlistContainer"
)

// object is one DIDL-Lite container or item. Empty fields are left out.
type object struct {
	id, parentID string
	title        string
	class        string
	container    bool
	childCount   int    // containers only; negative when unknown (the attribute is optional)
	refID        string // items only: the object this one refers to (a playlist entry's track)

	artist, albumArtist, album, genre string
	year, trackNo                     int
	artURL                            string
	res                               *resource
}

// resource is an item's res element: how to fetch it.
type resource struct {
	url                                 string
	protocolInfo                        string
	duration                            time.Duration
	size                                int64
	bitsPerSample, sampleRate, channels int
	bitrate                             int // kbit/s
}

// didl renders a DIDL-Lite document (ContentDirectory:1, appendix B).
func didl(objs []object) string {
	var b bytes.Buffer
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"`)
	b.WriteString(` xmlns:dc="http://purl.org/dc/elements/1.1/"`)
	b.WriteString(` xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"`)
	b.WriteString(` xmlns:dlna="urn:schemas-dlna-org:metadata-1-0/">`)
	for _, o := range objs {
		o.write(&b)
	}
	b.WriteString(`</DIDL-Lite>`)
	return b.String()
}

func (o *object) write(b *bytes.Buffer) {
	tag := "item"
	if o.container {
		tag = "container"
	}
	fmt.Fprintf(b, `<%s id="%s" parentID="%s" restricted="1"`, tag, attrEscape(o.id), attrEscape(o.parentID))
	if o.refID != "" {
		fmt.Fprintf(b, ` refID="%s"`, attrEscape(o.refID))
	}
	if o.container && o.childCount >= 0 {
		fmt.Fprintf(b, ` childCount="%d"`, o.childCount)
	}
	b.WriteString(`>`)
	elem(b, "dc:title", o.title)
	if o.artist != "" {
		elem(b, "dc:creator", o.artist)
		elem(b, "upnp:artist", o.artist)
	}
	if o.albumArtist != "" {
		b.WriteString(`<upnp:artist role="AlbumArtist">` + textEscape(o.albumArtist) + `</upnp:artist>`)
		if o.artist == "" {
			elem(b, "dc:creator", o.albumArtist)
		}
	}
	elem(b, "upnp:album", o.album)
	elem(b, "upnp:genre", o.genre)
	if o.trackNo > 0 {
		elem(b, "upnp:originalTrackNumber", strconv.Itoa(o.trackNo))
	}
	if o.year > 0 {
		elem(b, "dc:date", fmt.Sprintf("%04d-01-01", o.year))
	}
	if o.artURL != "" {
		b.WriteString(`<upnp:albumArtURI dlna:profileID="JPEG_SM">` + textEscape(o.artURL) + `</upnp:albumArtURI>`)
	}
	elem(b, "upnp:class", o.class)
	if r := o.res; r != nil {
		fmt.Fprintf(b, `<res protocolInfo="%s"`, attrEscape(r.protocolInfo))
		if r.duration > 0 {
			fmt.Fprintf(b, ` duration="%s"`, formatDuration(r.duration))
		}
		if r.size > 0 {
			fmt.Fprintf(b, ` size="%d"`, r.size)
		}
		if r.bitsPerSample > 0 {
			fmt.Fprintf(b, ` bitsPerSample="%d"`, r.bitsPerSample)
		}
		if r.sampleRate > 0 {
			fmt.Fprintf(b, ` sampleFrequency="%d"`, r.sampleRate)
		}
		if r.channels > 0 {
			fmt.Fprintf(b, ` nrAudioChannels="%d"`, r.channels)
		}
		if r.bitrate > 0 {
			fmt.Fprintf(b, ` bitrate="%d"`, r.bitrate*1000/8) // res@bitrate is in bytes per second
		}
		b.WriteString(`>` + textEscape(r.url) + `</res>`)
	}
	fmt.Fprintf(b, `</%s>`, tag)
}

// formatDuration renders res@duration as H+:MM:SS.F+.
func formatDuration(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func elem(b *bytes.Buffer, name, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, "<%s>%s</%s>", name, textEscape(value), name)
}

var (
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
)

func textEscape(s string) string { return textEscaper.Replace(s) }
func attrEscape(s string) string { return attrEscaper.Replace(s) }
