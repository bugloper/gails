package gails

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"runtime"
	"strings"
)

// Router registers routes. The App embeds the root Router; Group, Namespace
// and resource helpers create child routers that share the App's route table
// but carry their own path prefix, route-name prefix and middleware.
//
// Routes must be registered before the App starts serving; registering
// afterwards panics. Registration is not safe for concurrent use.
type Router struct {
	app        *App
	prefix     string
	namePrefix string
	mws        []Middleware
	root       bool
	used       bool
}

// Route is one registered method + pattern.
type Route struct {
	Method  string
	Pattern string
	// Handler is the handler's function name, for route listings.
	Handler string

	name       string
	namePrefix string
	segs       []segment
	paramNames []string
	h          HandlerFunc
	chained    http.Handler // h wrapped in route middleware; nil without any
	app        *App
}

// Name gives the route a name for URL generation. Inside a Namespace the
// namespace prefix is prepended ("admin_" + name). Duplicate names panic.
func (rt *Route) Name(name string) *Route {
	return rt.setName(rt.namePrefix + name)
}

func (rt *Route) setName(full string) *Route {
	rt.app.mustNotBeFrozen()
	if !paramName.MatchString(full) {
		panic(fmt.Sprintf("gails: invalid route name %q", full))
	}
	if prev, ok := rt.app.names[full]; ok {
		panic(fmt.Sprintf("gails: route name %q already used by %s %s", full, prev.Method, prev.Pattern))
	}
	if rt.name != "" {
		delete(rt.app.names, rt.name)
	}
	rt.name = full
	rt.app.names[full] = rt
	return rt
}

// RouteName returns the route's full name, or "".
func (rt *Route) RouteName() string { return rt.name }

// Use adds middleware. On the App's root router the middleware is global: it
// runs for every request, before routing, so it also sees 404s and CORS
// preflights. On a group it applies to the group's routes and must be called
// before any route is registered in that group.
func (r *Router) Use(mws ...Middleware) {
	r.app.mustNotBeFrozen()
	if r.root {
		r.app.global = append(r.app.global, mws...)
		return
	}
	if r.used {
		panic("gails: Router.Use must be called before routes are registered in the group")
	}
	r.mws = append(r.mws, mws...)
}

func (r *Router) child(prefix, namePrefix string) *Router {
	if prefix = joinPath(r.prefix, prefix); prefix == "/" {
		prefix = ""
	}
	return &Router{
		app:        r.app,
		prefix:     prefix,
		namePrefix: r.namePrefix + namePrefix,
		mws:        append([]Middleware(nil), r.mws...),
	}
}

// Group registers routes under a path prefix ("" for none) with their own
// middleware.
//
//	app.Group("/admin", func(r *gails.Router) {
//		r.Use(requireAdmin)
//		r.Get("/", admin.Dashboard)
//	})
func (r *Router) Group(prefix string, fn func(*Router)) {
	if prefix != "" {
		mustPrefix(prefix)
	}
	fn(r.child(prefix, ""))
}

// Namespace is Group plus a route-name prefix, like Rails' namespace:
// Namespace("api/v1", ...) mounts at /api/v1 and names routes "api_v1_...".
func (r *Router) Namespace(name string, fn func(*Router)) {
	name = strings.Trim(name, "/")
	if name == "" {
		panic("gails: Namespace needs a name")
	}
	fn(r.child("/"+name, strings.NewReplacer("/", "_", "-", "_").Replace(name)+"_"))
}

// Get registers a GET route. HEAD requests are served by GET routes unless a
// HEAD route is registered.
func (r *Router) Get(path string, h HandlerFunc, mws ...Middleware) *Route {
	return r.add(http.MethodGet, path, h, funcName(h), mws)
}

// Post registers a POST route.
func (r *Router) Post(path string, h HandlerFunc, mws ...Middleware) *Route {
	return r.add(http.MethodPost, path, h, funcName(h), mws)
}

// Put registers a PUT route.
func (r *Router) Put(path string, h HandlerFunc, mws ...Middleware) *Route {
	return r.add(http.MethodPut, path, h, funcName(h), mws)
}

// Patch registers a PATCH route.
func (r *Router) Patch(path string, h HandlerFunc, mws ...Middleware) *Route {
	return r.add(http.MethodPatch, path, h, funcName(h), mws)
}

// Delete registers a DELETE route.
func (r *Router) Delete(path string, h HandlerFunc, mws ...Middleware) *Route {
	return r.add(http.MethodDelete, path, h, funcName(h), mws)
}

// Head registers a HEAD route.
func (r *Router) Head(path string, h HandlerFunc, mws ...Middleware) *Route {
	return r.add(http.MethodHead, path, h, funcName(h), mws)
}

// Options registers an OPTIONS route. Without one, OPTIONS requests get 204
// with an Allow header.
func (r *Router) Options(path string, h HandlerFunc, mws ...Middleware) *Route {
	return r.add(http.MethodOptions, path, h, funcName(h), mws)
}

// Handle mounts a standard http.Handler for one method.
func (r *Router) Handle(method, path string, h http.Handler, mws ...Middleware) *Route {
	hf := func(c *Context) error {
		h.ServeHTTP(c.ResponseWriter(), c.Request())
		return nil
	}
	return r.add(method, path, hf, fmt.Sprintf("%T", h), mws)
}

func (r *Router) add(method, path string, h HandlerFunc, hname string, mws []Middleware) *Route {
	a := r.app
	a.mustNotBeFrozen()
	if h == nil {
		panic(fmt.Sprintf("gails: nil handler for %s %s", method, path))
	}
	if method == "" || strings.ToUpper(method) != method {
		panic(fmt.Sprintf("gails: method %q must be upper case", method))
	}
	full := joinPath(r.prefix, path)
	segs, err := parsePattern(full)
	if err != nil {
		panic("gails: " + err.Error())
	}
	rt := &Route{
		Method: method, Pattern: full, Handler: hname,
		namePrefix: r.namePrefix, segs: segs, h: h, app: a,
	}
	for _, s := range segs {
		if s.kind != segStatic {
			rt.paramNames = append(rt.paramNames, s.name)
		}
	}
	n := a.tree.insert(segs)
	if n.routes == nil {
		n.routes = map[string]*Route{}
	}
	if prev := n.routes[method]; prev != nil {
		panic(fmt.Sprintf("gails: %s %s conflicts with %s %s (same method and path shape)", method, full, prev.Method, prev.Pattern))
	}
	n.routes[method] = rt

	all := append(append([]Middleware(nil), r.mws...), mws...)
	if len(all) > 0 {
		var leaf http.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			c := req.Context().Value(contextKey{}).(*Context)
			c.rw.ResponseWriter = w
			c.req = req
			a.invoke(c, h)
		})
		for i := len(all) - 1; i >= 0; i-- {
			leaf = all[i](leaf)
		}
		rt.chained = leaf
	}
	a.routes = append(a.routes, rt)
	r.used = true
	return rt
}

func joinPath(prefix, p string) string {
	if p == "" || p == "/" {
		if prefix == "" {
			return "/"
		}
		return prefix
	}
	if !strings.HasPrefix(p, "/") {
		panic(fmt.Sprintf("gails: path %q must start with /", p))
	}
	return prefix + p
}

func mustPrefix(p string) {
	if !strings.HasPrefix(p, "/") || (len(p) > 1 && strings.HasSuffix(p, "/")) {
		panic(fmt.Sprintf("gails: group prefix %q must start with / and not end with /", p))
	}
}

// funcName names a handler for route listings, e.g.
// "controllers.PostsController.Index".
func funcName(h HandlerFunc) string {
	if h == nil {
		return ""
	}
	fn := runtime.FuncForPC(reflect.ValueOf(h).Pointer())
	if fn == nil {
		return "?"
	}
	name := fn.Name()
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(name, "-fm")
	return strings.NewReplacer("(", "", ")", "", "*", "").Replace(name)
}

// URL builds the path for a named route. params fill the route's parameters
// in order and are formatted with fmt.Sprint and path-escaped; a catch-all
// value keeps its slashes.
//
//	app.URL("post_comment", post.ID, comment.ID) // "/posts/7/comments/3"
func (a *App) URL(name string, params ...any) (string, error) {
	rt, ok := a.names[name]
	if !ok {
		return "", fmt.Errorf("gails: no route named %q", name)
	}
	if len(params) != len(rt.paramNames) {
		return "", fmt.Errorf("gails: route %q (%s) takes %d parameters, got %d", name, rt.Pattern, len(rt.paramNames), len(params))
	}
	if len(rt.segs) == 0 {
		return "/", nil
	}
	var b strings.Builder
	i := 0
	for _, s := range rt.segs {
		b.WriteByte('/')
		switch s.kind {
		case segStatic:
			b.WriteString(url.PathEscape(s.lit))
		case segParam:
			v := fmt.Sprint(params[i])
			i++
			if v == "" {
				return "", fmt.Errorf("gails: route %q: parameter %q is empty", name, s.name)
			}
			if s.cons != nil && !s.cons.match(v) {
				return "", fmt.Errorf("gails: route %q: %q does not satisfy {%s:%s}", name, v, s.name, s.ckey)
			}
			b.WriteString(url.PathEscape(v))
		case segCatchAll:
			v := fmt.Sprint(params[i])
			i++
			parts := strings.Split(v, "/")
			for j, p := range parts {
				parts[j] = url.PathEscape(p)
			}
			b.WriteString(strings.Join(parts, "/"))
		}
	}
	return b.String(), nil
}

// RouteInfo describes a registered route.
type RouteInfo struct {
	Name    string `json:"name,omitempty"`
	Method  string `json:"method"`
	Pattern string `json:"pattern"`
	Handler string `json:"handler"`
}

// Routes lists the registered routes in registration order.
func (a *App) Routes() []RouteInfo {
	out := make([]RouteInfo, len(a.routes))
	for i, rt := range a.routes {
		out[i] = RouteInfo{Name: rt.name, Method: rt.Method, Pattern: rt.Pattern, Handler: rt.Handler}
	}
	return out
}
