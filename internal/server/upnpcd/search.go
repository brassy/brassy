package upnpcd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/tallica/music-server/internal/library"
)

// searchCaps are the properties Search can match on.
const searchCaps = "dc:title,dc:creator,upnp:artist,upnp:album,upnp:class"

var errBadCriteria = &upnpError{708, "Unsupported or invalid search criteria"}

// Search (ContentDirectory:1, section 2.7.5). Candidates come from the library's
// full-text search on the quoted values in the criteria; each candidate is then
// checked against the whole expression. Criteria without a value to look up
// (such as "every album") match nothing: clients list everything by browsing.
// The search always covers the whole library, whatever the container.
func (s *Server) search(ctx context.Context, in map[string]string) (map[string]string, error) {
	start, err := parseUI4(in["StartingIndex"])
	if err != nil {
		return nil, errInvalidArgs
	}
	count, err := parseUI4(in["RequestedCount"])
	if err != nil {
		return nil, errInvalidArgs
	}
	if _, err := s.metadata(ctx, in["ContainerID"]); err != nil {
		if errors.Is(err, library.ErrNotFound) || errors.Is(err, errBadID) {
			return nil, &upnpError{710, "No such container"}
		}
		return nil, err
	}
	expr, err := parseCriteria(in["SearchCriteria"])
	if err != nil {
		return nil, errBadCriteria
	}
	var matches []object
	for _, term := range expr.terms() {
		res, err := s.o.Library.Search(ctx, term, nil, library.MaxLimit)
		if err != nil {
			return nil, err
		}
		for _, a := range res.Artists {
			matches = append(matches, s.artistObject(ctx, a, prefixArtist, idArtists))
		}
		for _, a := range res.Albums {
			matches = append(matches, s.albumObject(ctx, a))
		}
		for _, t := range res.Tracks {
			matches = append(matches, s.trackObject(ctx, t, ""))
		}
	}
	seen := map[string]bool{}
	var out []object
	for _, o := range matches {
		if !seen[o.id] && expr.match(&o) {
			seen[o.id] = true
			out = append(out, o)
		}
	}
	objs, total, _ := window(out, browseRequest{start: start, count: count})
	return s.result(ctx, objs, total)
}

// criteria is a parsed search expression: a relation, or an and/or of two criteria.
// A nil *criteria is "*" (everything).
type criteria struct {
	op          string // "and", "or", or a relational operator
	left, right *criteria
	prop, value string
}

// terms returns the values to look up: those that matching objects must contain.
func (c *criteria) terms() []string {
	if c == nil {
		return nil
	}
	switch c.op {
	case "and", "or":
		return append(c.left.terms(), c.right.terms()...)
	case "contains", "=":
		if c.prop != "upnp:class" && strings.TrimSpace(c.value) != "" {
			return []string{c.value}
		}
	}
	return nil
}

// match evaluates the expression for an object.
func (c *criteria) match(o *object) bool {
	if c == nil {
		return true
	}
	switch c.op {
	case "and":
		return c.left.match(o) && c.right.match(o)
	case "or":
		return c.left.match(o) || c.right.match(o)
	}
	vals, known := properties(o, c.prop)
	switch c.op {
	case "exists":
		return (len(vals) > 0) == (c.value == "true")
	case "derivedfrom":
		return known && len(vals) > 0 && (vals[0] == c.value || strings.HasPrefix(vals[0], c.value+"."))
	case "doesNotContain":
		for _, v := range vals {
			if strings.Contains(fold(v), fold(c.value)) {
				return false
			}
		}
		return true
	case "!=":
		for _, v := range vals {
			if fold(v) == fold(c.value) {
				return false
			}
		}
		return true
	}
	for _, v := range vals {
		a, b := fold(v), fold(c.value)
		var ok bool
		switch c.op {
		case "contains":
			ok = strings.Contains(a, b)
		case "=":
			ok = a == b
		case "<":
			ok = a < b
		case "<=":
			ok = a <= b
		case ">":
			ok = a > b
		case ">=":
			ok = a >= b
		}
		if ok {
			return true
		}
	}
	return false
}

// properties returns an object's values for a property, and whether the property is
// one Search supports.
func properties(o *object, prop string) ([]string, bool) {
	nonEmpty := func(vs ...string) []string {
		var out []string
		for _, v := range vs {
			if v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	switch prop {
	case "upnp:class":
		return []string{o.class}, true
	case "dc:title":
		return nonEmpty(o.title), true
	case "dc:creator", "upnp:artist":
		if o.class == classArtist {
			return nonEmpty(o.title), true
		}
		return nonEmpty(o.artist, o.albumArtist), true
	case "upnp:album":
		if o.class == classAlbum {
			return nonEmpty(o.title), true
		}
		return nonEmpty(o.album), true
	}
	return nil, false
}

// fold lowercases s and strips diacritics, matching how the full-text index compares.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// parseCriteria parses SearchCriteria (ContentDirectory:1, section 2.5.5). "and" binds
// tighter than "or".
func parseCriteria(s string) (*criteria, error) {
	if strings.TrimSpace(s) == "*" {
		return nil, nil
	}
	toks, err := tokenize(s)
	if err != nil {
		return nil, err
	}
	p := &critParser{toks: toks}
	c, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.toks) {
		return nil, fmt.Errorf("unexpected %q", p.toks[p.pos].text)
	}
	return c, nil
}

type token struct {
	text   string
	quoted bool
}

func tokenize(s string) ([]token, error) {
	var toks []token
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case ' ', '\t', '\r', '\n':
			i++
		case '(', ')':
			toks = append(toks, token{text: string(c)})
			i++
		case '"':
			var b strings.Builder
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				b.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, errors.New("unterminated string")
			}
			i++
			toks = append(toks, token{text: b.String(), quoted: true})
		default:
			j := i
			for j < len(s) && !strings.ContainsRune(" \t\r\n()\"", rune(s[j])) {
				j++
			}
			toks = append(toks, token{text: s[i:j]})
			i = j
		}
	}
	return toks, nil
}

type critParser struct {
	toks []token
	pos  int
}

func (p *critParser) peek() (token, bool) {
	if p.pos < len(p.toks) {
		return p.toks[p.pos], true
	}
	return token{}, false
}

func (p *critParser) next() (token, error) {
	t, ok := p.peek()
	if !ok {
		return token{}, errors.New("unexpected end of criteria")
	}
	p.pos++
	return t, nil
}

func (p *critParser) or() (*criteria, error) {
	return p.binary("or", p.and)
}

func (p *critParser) and() (*criteria, error) {
	return p.binary("and", p.primary)
}

func (p *critParser) binary(op string, operand func() (*criteria, error)) (*criteria, error) {
	left, err := operand()
	if err != nil {
		return nil, err
	}
	for {
		t, ok := p.peek()
		if !ok || t.quoted || !strings.EqualFold(t.text, op) {
			return left, nil
		}
		p.pos++
		right, err := operand()
		if err != nil {
			return nil, err
		}
		left = &criteria{op: op, left: left, right: right}
	}
}

var relOps = map[string]bool{"=": true, "!=": true, "<": true, "<=": true, ">": true, ">=": true,
	"contains": true, "doesNotContain": true, "derivedfrom": true, "exists": true}

func (p *critParser) primary() (*criteria, error) {
	t, err := p.next()
	if err != nil {
		return nil, err
	}
	if !t.quoted && t.text == "(" {
		c, err := p.or()
		if err != nil {
			return nil, err
		}
		if t, err := p.next(); err != nil || t.quoted || t.text != ")" {
			return nil, errors.New("missing )")
		}
		return c, nil
	}
	if t.quoted || t.text == ")" {
		return nil, fmt.Errorf("expected a property, got %q", t.text)
	}
	op, err := p.next()
	if err != nil || op.quoted || !relOps[op.text] {
		return nil, fmt.Errorf("expected an operator after %s", t.text)
	}
	val, err := p.next()
	if err != nil {
		return nil, err
	}
	if op.text == "exists" {
		if val.quoted || (val.text != "true" && val.text != "false") {
			return nil, errors.New("exists needs true or false")
		}
	} else if !val.quoted {
		return nil, fmt.Errorf("expected a quoted value after %s", op.text)
	}
	return &criteria{op: op.text, prop: t.text, value: val.text}, nil
}
