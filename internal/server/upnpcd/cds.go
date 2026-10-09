package upnpcd

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/store"
)

var errNoSuchObject = &upnpError{701, "No such object"}

// cdsHandlers implements ContentDirectory:1.
func (s *Server) cdsHandlers() map[string]handler {
	return map[string]handler{
		"GetSearchCapabilities": func(context.Context, map[string]string) (map[string]string, error) {
			return map[string]string{"SearchCaps": ""}, nil
		},
		// Objects come in a fixed order; SortCriteria is not supported.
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

// limit is how many children to return for a request: what was asked for, capped
// at the library's page size. Clients page on with StartingIndex.
func (r browseRequest) limit() int {
	if r.count <= 0 || r.count > library.MaxLimit {
		return library.MaxLimit
	}
	return r.count
}

func (s *Server) browse(ctx context.Context, in map[string]string) (map[string]string, error) {
	req, err := parseBrowse(in)
	if err != nil {
		return nil, err
	}
	var objs []object
	total := 1
	if req.children {
		objs, total, err = s.children(ctx, req)
	} else {
		var o object
		o, err = s.metadata(ctx, req.objectID)
		objs = []object{o}
	}
	if errors.Is(err, library.ErrNotFound) || errors.Is(err, errBadID) {
		return nil, errNoSuchObject
	}
	if err != nil {
		return nil, err
	}
	return s.result(ctx, objs, total)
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
