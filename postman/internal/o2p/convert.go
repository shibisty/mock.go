// Package o2p is a port of openapi-to-postmanv2 6.4.5's convertV2 (Postman's OpenAPI
// importer): an OpenAPI 3.0/3.1/3.2 or Swagger 2.0 document becomes a Postman v2.1
// collection, with the same folders, requests, parameters, bodies and example responses.
//
// Example data comes from a port of the json-schema-faker Postman bundles; with the same
// random sequence (Math.random) the collection is byte-for-byte what Postman makes.
package o2p

import (
	"math/rand"
	"time"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
	"mock/postman/internal/pmjsf"
	"mock/postman/internal/sdk"
)

// Options are convertV2's options (lower-case enum values, as computedOptions holds them).
type Options struct {
	RequestNameSource           string // "fallback" (default) or "url"
	IndentCharacter             string // "  " (default) or "\t"
	ParametersResolution        string // "schema" (default) or "example"
	FolderStrategy              string // "paths" (default) or "tags"
	NestedFolderHierarchy       bool
	StackLimit                  int // default 10
	IncludeAuthInfoInExample    bool
	EnableOptionalParameters    bool
	KeepImplicitHeaders         bool
	IncludeWebhooks             bool
	IncludeDeprecated           bool
	AlwaysInheritAuthentication bool
	PreferredRequestBodyType    string // "first-listed" (default), "x-www-form-urlencoded", "form-data", "raw"

	// Random is Math.random (nil: a random source); Now is the time in milliseconds since
	// the epoch (nil: the clock).
	Random func() float64
	Now    func() float64
}

// DefaultOptions returns convertV2's default options.
func DefaultOptions() Options {
	return Options{
		RequestNameSource:        "fallback",
		IndentCharacter:          "  ",
		ParametersResolution:     "schema",
		FolderStrategy:           "paths",
		StackLimit:               10,
		IncludeAuthInfoInExample: true,
		EnableOptionalParameters: true,
		IncludeDeprecated:        true,
		PreferredRequestBodyType: "first-listed",
	}
}

type cacheEntry struct {
	schema    any
	readOnly  *jsonv.Object
	writeOnly *jsonv.Object
}

// context is the SchemaPack the conversion runs on.
type context struct {
	openapi        *jsonv.Object
	opts           *Options
	concrete       concrete
	specComponents *jsonv.Object
	schemaCache    map[string]*cacheEntry
	fakerCache     map[string]any
	readOnly       *jsonv.Object
	writeOnly      *jsonv.Object
	faker          *pmjsf.Generator
	random         func() float64
	serverRegistry map[string]serverEntry
}

// Convert converts an OpenAPI or Swagger document (JSON or YAML text) to a Postman
// collection (its JSON form).
func Convert(data string, opts Options) (*jsonv.Object, error) {
	if opts.Random == nil {
		r := rand.New(rand.NewSource(time.Now().UnixNano()))
		opts.Random = r.Float64
	}
	if opts.Now == nil {
		opts.Now = func() float64 { return float64(time.Now().UnixMilli()) }
	}
	if opts.StackLimit == 0 {
		opts.StackLimit = 10
	}
	if opts.IndentCharacter == "" {
		opts.IndentCharacter = "  "
	}
	version := specVersion(data)
	c := concreteFor(version)
	if jsrt.IsEmpty(data) {
		return nil, &Error{"Empty input schema provided."}
	}
	spec, err := c.parseSpec(data, &opts)
	if err != nil {
		return nil, err
	}
	if perr := validatePaths(spec); perr != nil {
		return nil, perr
	}
	if version == "2.0" {
		converted, cerr := swaggerToOpenAPI(spec)
		if cerr != nil {
			return nil, cerr
		}
		spec = converted
	}
	openapi, ok := spec.(*jsonv.Object)
	if !ok {
		return nil, &Error{"Failed to generate collection."}
	}
	ctx := &context{
		openapi:     openapi,
		opts:        &opts,
		concrete:    c,
		schemaCache: map[string]*cacheEntry{},
		fakerCache:  map[string]any{},
		readOnly:    jsonv.NewObject(),
		writeOnly:   jsonv.NewObject(),
		random:      opts.Random,
	}
	ctx.specComponents = c.requiredData(openapi)
	ctx.faker = pmjsf.New(opts.Random)
	ctx.faker.Now = opts.Now
	ctx.faker.ValidateExample = func(s *jsonv.Object, ex any) bool {
		errs, ok := validateSchema(s, ex, validateOptions{ignoreUnresolvedVariables: true})
		return ok && len(errs) == 0
	}
	var out *jsonv.Object
	if e := jsrt.Catch(func() { out = ctx.convert() }); e != nil {
		return nil, &Error{e.Message}
	}
	return out, nil
}

// convert is libV2's convertV2.
func (ctx *context) convert() *jsonv.Object {
	tree := ctx.skeletonTree()
	order := tree.preorder("root:collection")
	var collection *jsonv.Object
	for _, id := range order {
		node := tree.node(id)
		switch node.typ {
		case "collection":
			data, variables := ctx.collectionData()
			collection = sdk.NewCollection(data).ToJSON().(*jsonv.Object)
			vars, _ := collection.Value("variable").([]any)
			collection.Set("variable", append(vars, variables...))
			node.ref = collection
		case "folder", "webhook~folder":
			folder := folderData(node)
			parent := tree.node(tree.predecessor(id))
			items, _ := parent.ref.Value("item").([]any)
			if items == nil {
				items = []any{}
			}
			parent.ref.Set("item", append(items, folder))
			node.ref = folder
		case "request", "webhook~request":
			var pathItem any
			if node.typ == "request" {
				pathItem = jsrt.GetPath(ctx.openapi.Value("paths"), node.path)
			} else {
				pathItem = jsrt.GetPath(ctx.openapi.Value("webhooks"), node.path)
			}
			if ref, ok := jsrt.Prop(pathItem, "$ref").(string); ok && ref != "" {
				pathItem = ctx.resolveRefFromSchema(ref, 0, nil)
			} else if r := jsrt.Prop(pathItem, "$ref"); jsrt.Truthy(r) {
				pathItem = ctx.resolveRefFromSchema(jsrt.ToString(r), 0, nil)
			}
			if node.typ == "webhook~request" && node.method == "parameters" {
				break
			}
			var requestObject *jsonv.Object
			var collectionVariables []any
			failed := jsrt.Catch(func() {
				request, vars := ctx.resolvePostmanRequest(pathItem, node.path, node.method, node.requestMethod)
				requestObject = generateRequestItemObject(request)
				if node.requestMethod != "" {
					requestObject.Value("request").(*jsonv.Object).Set("method", node.requestMethod)
				}
				collectionVariables = vars
			})
			if failed != nil {
				// the request is left out (the error is recorded as a conversion issue)
				break
			}
			vars, _ := collection.Value("variable").([]any)
			collection.Set("variable", append(vars, collectionVariables...))
			parent := tree.node(tree.predecessor(id))
			items, _ := parent.ref.Value("item").([]any)
			if items == nil {
				items = []any{}
			}
			parent.ref.Set("item", append(items, requestObject))
			node.ref = requestObject
		}
	}
	if vars, _ := collection.Value("variable").([]any); len(vars) > 0 {
		var uniq []any
		seen := map[string]bool{}
		for _, v := range vars {
			k := jsrt.ToString(jsrt.Prop(v, "key"))
			if jsrt.IsUndef(jsrt.Prop(v, "key")) {
				k = "\x00undefined"
			}
			if seen[k] {
				continue
			}
			seen[k] = true
			uniq = append(uniq, v)
		}
		collection.Set("variable", uniq)
	}
	return collection
}

// folderData is generateFolderFromOpenAPI(context, node).data.
func folderData(node *treeNode) *jsonv.Object {
	name := node.name
	if node.typ == "webhook~folder" {
		name = "Webhooks"
	}
	o := jsonv.NewObject()
	if node.typ != "webhook~folder" && !node.hasName {
		o.Set("name", "FOLDER")
	} else {
		o.Set("name", name)
	}
	if node.hasDescription {
		o.Set("description", node.description)
	} else {
		o.Set("description", "")
	}
	o.Set("item", []any{})
	return o
}

// ---- graphlib ----

type treeNode struct {
	typ            string
	name           string
	hasName        bool
	description    any
	hasDescription bool
	path           string
	method         string
	requestMethod  string
	ref            *jsonv.Object
}

// graph is the part of graphlib's Graph the skeleton tree uses: nodes, edges in insertion
// order, preorder traversal.
type graph struct {
	nodes map[string]*treeNode
	succ  map[string][]string
	pred  map[string][]string
	edges map[[2]string]bool
}

func newGraph() *graph {
	return &graph{nodes: map[string]*treeNode{}, succ: map[string][]string{}, pred: map[string][]string{}, edges: map[[2]string]bool{}}
}

func (g *graph) setNode(id string, n *treeNode) { g.nodes[id] = n }
func (g *graph) hasNode(id string) bool         { _, ok := g.nodes[id]; return ok }
func (g *graph) node(id string) *treeNode       { return g.nodes[id] }

func (g *graph) setEdge(from, to string) {
	if !g.hasNode(from) {
		g.nodes[from] = &treeNode{}
	}
	if !g.hasNode(to) {
		g.nodes[to] = &treeNode{}
	}
	if g.edges[[2]string{from, to}] {
		return
	}
	g.edges[[2]string{from, to}] = true
	g.succ[from] = append(g.succ[from], to)
	g.pred[to] = append(g.pred[to], from)
}

func (g *graph) hasEdge(from, to string) bool { return g.edges[[2]string{from, to}] }

func (g *graph) predecessor(id string) string {
	if p := g.pred[id]; len(p) > 0 {
		return orderedKeys(p)[0]
	}
	return ""
}

// orderedKeys orders a node's neighbour ids as Object.keys would (integer-like ids first).
func orderedKeys(ids []string) []string {
	o := jsonv.NewObject()
	for _, id := range ids {
		o.Set(id, true)
	}
	return o.Keys()
}

func (g *graph) preorder(root string) []string {
	var acc []string
	visited := map[string]bool{}
	var dfs func(v string)
	dfs = func(v string) {
		if visited[v] {
			return
		}
		visited[v] = true
		acc = append(acc, v)
		for _, w := range orderedKeys(g.succ[v]) {
			dfs(w)
		}
	}
	if g.hasNode(root) {
		dfs(root)
	}
	return acc
}
