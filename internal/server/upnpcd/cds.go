package upnpcd

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/tallica/music-server/internal/store"
)

var errNoSuchObject = &upnpError{701, "No such object"}

// cdsHandlers implements ContentDirectory:1.
func (s *Server) cdsHandlers() map[string]handler {
	return map[string]handler{
		"GetSearchCapabilities": func(context.Context, map[string]string) (map[string]string, error) {
			return map[string]string{"SearchCaps": ""}, nil
		},
		"GetSortCapabilities": func(context.Context, map[string]string) (map[string]string, error) {
			return map[string]string{"SortCaps": ""}, nil
		},
		"GetSystemUpdateID": func(ctx context.Context, _ map[string]string) (map[string]string, error) {
			id, err := store.SystemUpdateID(ctx, s.o.DB.R)
			if err != nil {
				return nil, err
			}
			return map[string]string{"Id": strconv.FormatInt(id, 10)}, nil
		},
		"Browse": s.browse,
		"Search": func(ctx context.Context, _ map[string]string) (map[string]string, error) {
			return s.result(ctx, nil, 0)
		},
	}
}

// browseRequest holds Browse's arguments (ContentDirectory:1, section 2.7.4).
type browseRequest struct {
	objectID string
	children bool // BrowseDirectChildren rather than BrowseMetadata
	start    int
	count    int // 0 means all
}

func parseBrowse(in map[string]string) (browseRequest, error) {
	req := browseRequest{objectID: in["ObjectID"]}
	switch in["BrowseFlag"] {
	case "BrowseMetadata":
	case "BrowseDirectChildren":
		req.children = true
	default:
		return req, errInvalidArgs
	}
	var err error
	if req.start, err = parseUI4(in["StartingIndex"]); err != nil {
		return req, errInvalidArgs
	}
	if req.count, err = parseUI4(in["RequestedCount"]); err != nil {
		return req, errInvalidArgs
	}
	return req, nil
}

func parseUI4(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s, 10, 32)
	return int(n), err
}

func (s *Server) browse(ctx context.Context, in map[string]string) (map[string]string, error) {
	req, err := parseBrowse(in)
	if err != nil {
		return nil, err
	}
	if req.objectID != "0" {
		return nil, errNoSuchObject
	}
	if !req.children {
		root := object{id: "0", parentID: "-1", title: s.o.Name, class: "object.container", container: true}
		return s.result(ctx, []object{root}, 1)
	}
	return s.result(ctx, nil, 0)
}

// object is one DIDL-Lite container or item.
type object struct {
	id, parentID string
	title        string
	class        string
	container    bool
	childCount   int
}

// result renders objects as a Browse or Search result.
func (s *Server) result(ctx context.Context, objs []object, total int) (map[string]string, error) {
	id, err := store.SystemUpdateID(ctx, s.o.DB.R)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"Result":         didl(objs),
		"NumberReturned": strconv.Itoa(len(objs)),
		"TotalMatches":   strconv.Itoa(total),
		"UpdateID":       strconv.FormatInt(id, 10),
	}, nil
}

// didl renders a DIDL-Lite document (ContentDirectory:1, appendix B).
func didl(objs []object) string {
	var b bytes.Buffer
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"`)
	b.WriteString(` xmlns:dc="http://purl.org/dc/elements/1.1/"`)
	b.WriteString(` xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">`)
	for _, o := range objs {
		if o.container {
			fmt.Fprintf(&b, `<container id="%s" parentID="%s" restricted="1" childCount="%d">`,
				attrEscape(o.id), attrEscape(o.parentID), o.childCount)
		} else {
			fmt.Fprintf(&b, `<item id="%s" parentID="%s" restricted="1">`, attrEscape(o.id), attrEscape(o.parentID))
		}
		elem(&b, "dc:title", o.title)
		elem(&b, "upnp:class", o.class)
		if o.container {
			b.WriteString(`</container>`)
		} else {
			b.WriteString(`</item>`)
		}
	}
	b.WriteString(`</DIDL-Lite>`)
	return b.String()
}

func elem(b *bytes.Buffer, name, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, "<%s>", name)
	b.WriteString(textEscape(value))
	fmt.Fprintf(b, "</%s>", name)
}

var (
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
)

func textEscape(s string) string { return textEscaper.Replace(s) }
func attrEscape(s string) string { return attrEscaper.Replace(s) }
