package gails

import (
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/gails/gails/internal/naming"
)

// The conventional RESTful actions. A controller passed to Resources or
// Resource gets a route for each of these interfaces it implements.
type (
	Indexer   interface{ Index(*Context) error }   // GET    /posts
	Newer     interface{ New(*Context) error }     // GET    /posts/new
	Creator   interface{ Create(*Context) error }  // POST   /posts
	Shower    interface{ Show(*Context) error }    // GET    /posts/{id}
	Editor    interface{ Edit(*Context) error }    // GET    /posts/{id}/edit
	Updater   interface{ Update(*Context) error }  // PATCH  /posts/{id} (and PUT)
	Destroyer interface{ Destroy(*Context) error } // DELETE /posts/{id}
)

var actionOrder = []string{"index", "new", "create", "show", "edit", "update", "destroy"}

// ResourceOption customizes Resources and Resource.
type ResourceOption func(*resourceOptions)

type resourceOptions struct {
	only, except map[string]bool
	mws          []Middleware
}

// Only restricts a resource to the named actions ("index", "show", ...).
// Naming an action the controller does not implement panics.
func Only(actions ...string) ResourceOption {
	set := actionSet(actions)
	return func(o *resourceOptions) { o.only = set }
}

// Except removes the named actions from a resource.
func Except(actions ...string) ResourceOption {
	set := actionSet(actions)
	return func(o *resourceOptions) {
		if o.except == nil {
			o.except = map[string]bool{}
		}
		for a := range set {
			o.except[a] = true
		}
	}
}

// With applies middleware to every route of the resource (not to nested
// resources; put shared middleware on a Group instead).
func With(mws ...Middleware) ResourceOption {
	return func(o *resourceOptions) { o.mws = append(o.mws, mws...) }
}

func actionSet(actions []string) map[string]bool {
	m := map[string]bool{}
	for _, a := range actions {
		valid := false
		for _, k := range actionOrder {
			valid = valid || k == a
		}
		if !valid {
			panic(fmt.Sprintf("gails: unknown action %q (want one of %s)", a, strings.Join(actionOrder, ", ")))
		}
		m[a] = true
	}
	return m
}

// Resource is returned by Resources and Resource for adding nested,
// member and collection routes.
type Resource struct {
	r              *Router
	collectionPath string // relative to r's prefix: "/posts"
	memberPath     string // "/posts/{id}" (same as collection for singular)
	nestedParam    string // "{post_id}"
	singular       string
}

var resourceName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type action struct {
	name    string
	method  string
	member  bool
	suffix  string
	handler HandlerFunc
}

func controllerActions(ctrl any) map[string]HandlerFunc {
	m := map[string]HandlerFunc{}
	if c, ok := ctrl.(Indexer); ok {
		m["index"] = c.Index
	}
	if c, ok := ctrl.(Newer); ok {
		m["new"] = c.New
	}
	if c, ok := ctrl.(Creator); ok {
		m["create"] = c.Create
	}
	if c, ok := ctrl.(Shower); ok {
		m["show"] = c.Show
	}
	if c, ok := ctrl.(Editor); ok {
		m["edit"] = c.Edit
	}
	if c, ok := ctrl.(Updater); ok {
		m["update"] = c.Update
	}
	if c, ok := ctrl.(Destroyer); ok {
		m["destroy"] = c.Destroy
	}
	return m
}

func selectActions(ctrl any, name string, opts []ResourceOption) (map[string]HandlerFunc, resourceOptions) {
	var o resourceOptions
	for _, opt := range opts {
		opt(&o)
	}
	impl := controllerActions(ctrl)
	for a := range o.only {
		if impl[a] == nil {
			panic(fmt.Sprintf("gails: resource %q: Only(%q) but %T has no %s method", name, a, ctrl, strings.ToUpper(a[:1])+a[1:]))
		}
	}
	out := map[string]HandlerFunc{}
	for a, h := range impl {
		if (o.only == nil || o.only[a]) && !o.except[a] {
			out[a] = h
		}
	}
	if len(out) == 0 {
		panic(fmt.Sprintf("gails: resource %q: %T implements none of the selected actions (Index, New, Create, Show, Edit, Update, Destroy)", name, ctrl))
	}
	return out, o
}

// Resources registers the RESTful routes for a plural resource, like Rails'
// resources. name is the URL segment and the base of the route names:
//
//	r.Resources("posts", PostsController{})
//
//	GET    /posts            Index    posts
//	GET    /posts/new        New      new_post
//	POST   /posts            Create
//	GET    /posts/{id}       Show     post
//	GET    /posts/{id}/edit  Edit     edit_post
//	PATCH  /posts/{id}       Update   (also PUT)
//	DELETE /posts/{id}       Destroy
//
// Only actions the controller implements are registered.
func (r *Router) Resources(name string, ctrl any, opts ...ResourceOption) *Resource {
	if !resourceName.MatchString(name) {
		panic(fmt.Sprintf("gails: resource name %q must be snake_case", name))
	}
	acts, o := selectActions(ctrl, name, opts)
	singular := naming.Singularize(name)
	collName := r.namePrefix + name
	if singular == name { // uncountable, e.g. "news"
		collName += "_index"
	}
	memberName := r.namePrefix + singular

	coll := "/" + name
	member := coll + "/{id}"
	r.registerActions(ctrl, []action{
		{"index", http.MethodGet, false, "", acts["index"]},
		{"create", http.MethodPost, false, "", acts["create"]},
		{"new", http.MethodGet, false, "/new", acts["new"]},
		{"show", http.MethodGet, true, "", acts["show"]},
		{"update", http.MethodPatch, true, "", acts["update"]},
		{"update", http.MethodPut, true, "", acts["update"]},
		{"destroy", http.MethodDelete, true, "", acts["destroy"]},
		{"edit", http.MethodGet, true, "/edit", acts["edit"]},
	}, coll, member, collName, memberName, "new_"+memberName, "edit_"+memberName, o.mws)

	return &Resource{r: r, collectionPath: coll, memberPath: member, nestedParam: "/{" + singular + "_id}", singular: singular}
}

// Resource registers routes for a singular resource, like Rails' resource:
// a thing there is exactly one of in context (the current user's profile),
// so there is no index and no {id}.
//
//	r.Resource("profile", ProfileController{})
//
//	GET    /profile/new   New      new_profile
//	POST   /profile       Create
//	GET    /profile       Show     profile
//	GET    /profile/edit  Edit     edit_profile
//	PATCH  /profile       Update   (also PUT)
//	DELETE /profile       Destroy
func (r *Router) Resource(name string, ctrl any, opts ...ResourceOption) *Resource {
	if !resourceName.MatchString(name) {
		panic(fmt.Sprintf("gails: resource name %q must be snake_case", name))
	}
	acts, o := selectActions(ctrl, name, append(opts, Except("index")))
	full := r.namePrefix + name
	path := "/" + name
	r.registerActions(ctrl, []action{
		{"show", http.MethodGet, true, "", acts["show"]}, // first, so it gets the name
		{"create", http.MethodPost, false, "", acts["create"]},
		{"new", http.MethodGet, false, "/new", acts["new"]},
		{"update", http.MethodPatch, true, "", acts["update"]},
		{"update", http.MethodPut, true, "", acts["update"]},
		{"destroy", http.MethodDelete, true, "", acts["destroy"]},
		{"edit", http.MethodGet, true, "/edit", acts["edit"]},
	}, path, path, full, full, "new_"+full, "edit_"+full, o.mws)
	return &Resource{r: r, collectionPath: path, memberPath: path, singular: name}
}

// registerActions adds the routes and names the first route on each path.
func (r *Router) registerActions(ctrl any, acts []action, coll, member, collName, memberName, newName, editName string, mws []Middleware) {
	t := reflect.TypeOf(ctrl)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	ctrlName := t.String() // "controllers.PostsController"
	named := map[string]bool{}
	nameFor := func(a action) string {
		switch {
		case a.suffix == "/new":
			return newName
		case a.suffix == "/edit":
			return editName
		case a.member:
			return memberName
		}
		return collName
	}
	for _, a := range acts {
		if a.handler == nil {
			continue
		}
		path := coll
		if a.member {
			path = member
		}
		hname := ctrlName + "." + strings.ToUpper(a.name[:1]) + a.name[1:]
		rt := r.add(a.method, joinPath(path, a.suffix), a.handler, hname, mws)
		if n := nameFor(a); !named[n] {
			named[n] = true
			rt.setName(n) // n already includes the namespace prefix
		}
	}
}

// Nested registers routes under one member of this resource, using a
// "{singular_id}" parameter and a "singular_" name prefix:
//
//	r.Resources("posts", posts).Nested(func(r *gails.Router) {
//		r.Resources("comments", comments) // /posts/{post_id}/comments, post_comments
//	})
func (res *Resource) Nested(fn func(*Router)) *Resource {
	p := res.collectionPath
	if res.nestedParam != "" {
		p += res.nestedParam
	}
	fn(res.r.child(p, res.singular+"_"))
	return res
}

// Member registers extra routes on one member (/posts/{id}/...). Name them
// explicitly with Route.Name.
func (res *Resource) Member(fn func(*Router)) *Resource {
	fn(res.r.child(res.memberPath, ""))
	return res
}

// Collection registers extra routes on the collection (/posts/...).
func (res *Resource) Collection(fn func(*Router)) *Resource {
	fn(res.r.child(res.collectionPath, ""))
	return res
}
