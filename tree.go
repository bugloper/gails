package gails

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// The route tree is a trie of path segments. Each node can have static
// children, parameter edges (constrained edges first, in registration order,
// then at most one unconstrained edge) and one catch-all child. Matching
// tries them in that order and backtracks, so /posts/new beats /posts/{id},
// and a failed constraint falls through to the next candidate.

type segKind uint8

const (
	segStatic segKind = iota
	segParam
	segCatchAll
)

type segment struct {
	kind segKind
	lit  string      // static text (unescaped)
	name string      // parameter name
	cons *constraint // nil when unconstrained
	ckey string      // constraint spec, used to share edges
}

type constraint struct {
	spec  string
	match func(string) bool
}

var paramName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func newConstraint(spec string) (*constraint, error) {
	switch spec {
	case "int":
		return &constraint{spec, func(s string) bool {
			if s == "" || len(s) > 19 {
				return false
			}
			for i := 0; i < len(s); i++ {
				if s[i] < '0' || s[i] > '9' {
					return false
				}
			}
			return true
		}}, nil
	case "uuid":
		return &constraint{spec, isUUID}, nil
	}
	re, err := regexp.Compile("^(?:" + spec + ")$")
	if err != nil {
		return nil, fmt.Errorf("invalid constraint %q: %v", spec, err)
	}
	return &constraint{spec, re.MatchString}, nil
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// parsePattern parses "/posts/{post_id:int}/files/{path...}".
func parsePattern(p string) ([]segment, error) {
	if !strings.HasPrefix(p, "/") {
		return nil, fmt.Errorf("pattern %q must start with /", p)
	}
	if p == "/" {
		return nil, nil
	}
	if strings.HasSuffix(p, "/") {
		return nil, fmt.Errorf("pattern %q must not end with / (trailing slashes are redirected)", p)
	}
	parts := strings.Split(p[1:], "/")
	segs := make([]segment, 0, len(parts))
	seen := map[string]bool{}
	for i, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("pattern %q has an empty segment", p)
		}
		if !strings.HasPrefix(part, "{") {
			if strings.ContainsAny(part, "{}") {
				return nil, fmt.Errorf("pattern %q: segment %q mixes text and a parameter; parameters must be whole segments", p, part)
			}
			lit, err := url.PathUnescape(part)
			if err != nil {
				return nil, fmt.Errorf("pattern %q: %v", p, err)
			}
			segs = append(segs, segment{kind: segStatic, lit: lit})
			continue
		}
		inner := strings.TrimPrefix(part, "{")
		inner, closed := strings.CutSuffix(inner, "}")
		if !closed || strings.ContainsAny(inner, "{}") && !strings.Contains(inner, ":") {
			return nil, fmt.Errorf("pattern %q: segment %q is not a valid parameter; parameters must be whole segments like {id}", p, part)
		}
		seg := segment{kind: segParam}
		if name, ok := strings.CutSuffix(inner, "..."); ok {
			if i != len(parts)-1 {
				return nil, fmt.Errorf("pattern %q: catch-all {%s} must be the last segment", p, inner)
			}
			seg.kind, inner = segCatchAll, name
		}
		name, spec, hasSpec := strings.Cut(inner, ":")
		if !paramName.MatchString(name) {
			return nil, fmt.Errorf("pattern %q: invalid parameter name %q", p, name)
		}
		if seen[name] {
			return nil, fmt.Errorf("pattern %q: duplicate parameter %q", p, name)
		}
		seen[name] = true
		seg.name = name
		if hasSpec {
			if seg.kind == segCatchAll {
				return nil, fmt.Errorf("pattern %q: catch-all parameters cannot have constraints", p)
			}
			c, err := newConstraint(spec)
			if err != nil {
				return nil, fmt.Errorf("pattern %q: %v", p, err)
			}
			seg.cons, seg.ckey = c, spec
		}
		segs = append(segs, seg)
	}
	return segs, nil
}

type paramEdge struct {
	key   string
	cons  *constraint
	child *node
}

type node struct {
	static   map[string]*node
	params   []*paramEdge
	catchAll *node
	routes   map[string]*Route // by method
}

func (n *node) insert(segs []segment) *node {
	cur := n
	for _, s := range segs {
		switch s.kind {
		case segStatic:
			if cur.static == nil {
				cur.static = map[string]*node{}
			}
			next := cur.static[s.lit]
			if next == nil {
				next = &node{}
				cur.static[s.lit] = next
			}
			cur = next
		case segParam:
			var edge *paramEdge
			for _, e := range cur.params {
				if e.key == s.ckey {
					edge = e
					break
				}
			}
			if edge == nil {
				edge = &paramEdge{key: s.ckey, cons: s.cons, child: &node{}}
				// Constrained edges are tried before the unconstrained one.
				if s.cons != nil && len(cur.params) > 0 && cur.params[len(cur.params)-1].cons == nil {
					last := cur.params[len(cur.params)-1]
					cur.params = append(cur.params[:len(cur.params)-1], edge, last)
				} else {
					cur.params = append(cur.params, edge)
				}
			}
			cur = edge.child
		case segCatchAll:
			if cur.catchAll == nil {
				cur.catchAll = &node{}
			}
			cur = cur.catchAll
		}
	}
	return cur
}

// matcher holds the state of one lookup. Param values are recorded escaped
// and unescaped only once a route has matched.
type matcher struct {
	method   string
	params   []string
	pathNode *node // first node whose path matched, for 405 responses
}

func (m *matcher) routeFor(n *node) *Route {
	if len(n.routes) == 0 {
		return nil
	}
	if m.pathNode == nil {
		m.pathNode = n
	}
	if r := n.routes[m.method]; r != nil {
		return r
	}
	if m.method == "HEAD" {
		return n.routes["GET"]
	}
	return nil
}

// find matches the escaped path remainder rest (without its leading slash).
// done means there are no segments left.
func (m *matcher) find(n *node, rest string, done bool) *Route {
	if done {
		return m.routeFor(n)
	}
	seg, next, more := strings.Cut(rest, "/")

	if n.static != nil {
		key := seg
		if strings.IndexByte(seg, '%') >= 0 {
			if u, err := url.PathUnescape(seg); err == nil {
				key = u
			}
		}
		if child := n.static[key]; child != nil {
			if r := m.find(child, next, !more); r != nil {
				return r
			}
		}
	}
	if seg != "" {
		for _, e := range n.params {
			if e.cons != nil && !e.cons.match(unescape(seg)) {
				continue
			}
			m.params = append(m.params, seg)
			if r := m.find(e.child, next, !more); r != nil {
				return r
			}
			m.params = m.params[:len(m.params)-1]
		}
	}
	if n.catchAll != nil {
		m.params = append(m.params, rest)
		if r := m.routeFor(n.catchAll); r != nil {
			return r
		}
		m.params = m.params[:len(m.params)-1]
	}
	return nil
}

func unescape(s string) string {
	if strings.IndexByte(s, '%') < 0 {
		return s
	}
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// allowed lists the methods registered on n, adding HEAD for GET and OPTIONS.
func (n *node) allowed() string {
	ms := make([]string, 0, len(n.routes)+2)
	for m := range n.routes {
		ms = append(ms, m)
	}
	if n.routes["GET"] != nil && n.routes["HEAD"] == nil {
		ms = append(ms, "HEAD")
	}
	if n.routes["OPTIONS"] == nil {
		ms = append(ms, "OPTIONS")
	}
	sort.Strings(ms)
	return strings.Join(ms, ", ")
}

// cleanPath returns the canonical form of an escaped request path: no "."
// or ".." elements and no repeated slashes, keeping a trailing slash, as
// net/http.ServeMux does.
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	if !strings.Contains(p, "//") && !strings.Contains(p, "/.") {
		return p
	}
	parts := strings.Split(p[1:], "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		switch s {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, s)
		}
	}
	np := "/" + strings.Join(out, "/")
	last := parts[len(parts)-1]
	if (last == "" || last == "." || last == "..") && np != "/" {
		np += "/"
	}
	return np
}
