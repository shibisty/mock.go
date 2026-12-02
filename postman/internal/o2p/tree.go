package o2p

import (
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// generateSkeletionTreeFromOpenAPI.js and the oas32Utils operation helpers.

var standardMethods = []string{"get", "head", "post", "put", "patch", "delete", "connect", "options", "trace"}

type operation struct {
	method        string
	requestMethod string
	op            any
}

// pathItemOperations is getPathItemOperations(pathItem, standardMethods, is32).
func pathItemOperations(pathItem any, methods []string, is32 bool) []operation {
	var ops []operation
	fixed := methods
	if is32 {
		fixed = append(append([]string(nil), methods...), "query")
	}
	if !jsrt.IsObject(pathItem) {
		return ops
	}
	for _, key := range jsrt.Keys(pathItem) {
		if jsrt.IncludesString(fixed, key) {
			ops = append(ops, operation{method: key, op: jsrt.Prop(pathItem, key)})
		}
	}
	add, ok := jsrt.Prop(pathItem, "additionalOperations").(*jsonv.Object)
	if !is32 || !ok {
		return ops
	}
	for _, method := range add.Keys() {
		op := add.Value(method)
		ml := strings.ToLower(method)
		if method == "" || !jsrt.IsObject(op) || (jsrt.IncludesString(fixed, ml) && jsrt.Has(pathItem, ml)) {
			continue
		}
		ops = append(ops, operation{method: method, requestMethod: method, op: op})
	}
	return ops
}

func deprecated(op any) bool { return jsrt.Truthy(jsrt.Prop(op, "deprecated")) }

// compact is lodash compact for strings.
func compact(parts []string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (ctx *context) resolvePathItem(methods any) any {
	if ref := jsrt.Prop(methods, "$ref"); jsrt.Truthy(ref) {
		return ctx.resolveRefFromSchema(jsrt.ToString(ref), 0, nil)
	}
	return methods
}

func (ctx *context) skeletonTree() *graph {
	is32 := isOpenAPI32(ctx.openapi)
	var tree *graph
	switch ctx.opts.FolderStrategy {
	case "tags":
		if ctx.opts.NestedFolderHierarchy {
			tree = ctx.treeFromNestedTags(is32)
		} else {
			tree = ctx.treeFromTags(is32)
		}
	case "paths":
		tree = ctx.treeFromPaths(is32)
	default:
		jsrt.Throw("Error", "generateSkeletonTreeFromOpenAPI~folderStrategy not valid")
	}
	if ctx.opts.IncludeWebhooks {
		ctx.webhookEndpoints(tree, is32)
	}
	return tree
}

func newRoot() *graph {
	tree := newGraph()
	tree.setNode("root:collection", &treeNode{typ: "collection"})
	return tree
}

func (ctx *context) treeFromPaths(is32 bool) *graph {
	tree := newRoot()
	paths := jsrt.Keys(ctx.openapi.Value("paths"))
	if len(paths) == 0 {
		return tree
	}
	for _, completePath := range paths {
		var split []string
		if completePath == "/" {
			split = []string{completePath}
		} else {
			split = compact(strings.Split(completePath, "/"))
		}
		if len(split) == 1 {
			methods := ctx.resolvePathItem(jsrt.Prop(ctx.openapi.Value("paths"), completePath))
			for _, op := range pathItemOperations(methods, standardMethods, is32) {
				if !ctx.opts.IncludeDeprecated && deprecated(op.op) {
					continue
				}
				folderID := "path:folder:" + split[0]
				if !tree.hasNode(folderID) {
					tree.setNode(folderID, &treeNode{typ: "folder", name: split[0], hasName: true, path: split[0]})
					tree.setEdge("root:collection", folderID)
				}
				reqID := "path:request:" + split[0] + ":" + op.method
				tree.setNode(reqID, &treeNode{typ: "request", path: completePath, method: op.method, requestMethod: op.requestMethod})
				tree.setEdge(folderID, reqID)
			}
			continue
		}
		for index, p := range split {
			previous := strings.Join(split[:index], "/")
			identifier := strings.Join(split[:index+1], "/")
			if index+1 == len(split) {
				methods := ctx.resolvePathItem(jsrt.Prop(ctx.openapi.Value("paths"), completePath))
				for _, op := range pathItemOperations(methods, standardMethods, is32) {
					if !ctx.opts.IncludeDeprecated && deprecated(op.op) {
						continue
					}
					folderID := "path:folder:" + identifier
					if !tree.hasNode(folderID) {
						tree.setNode(folderID, &treeNode{typ: "folder", name: p, hasName: true, path: p})
						from := "path:folder:" + previous
						if index == 0 {
							from = "root:collection"
						}
						tree.setEdge(from, folderID)
					}
					reqID := "path:request:" + identifier + ":" + op.method
					tree.setNode(reqID, &treeNode{typ: "request", path: completePath, method: op.method, requestMethod: op.requestMethod})
					tree.setEdge(folderID, reqID)
				}
				continue
			}
			from := "path:folder:" + previous
			if index == 0 {
				from = "root:collection"
			}
			to := "path:folder:" + identifier
			if !tree.hasNode(to) {
				tree.setNode(to, &treeNode{typ: "folder", name: p, hasName: true, path: p})
			}
			if !tree.hasEdge(from, to) {
				tree.setEdge(from, to)
			}
		}
	}
	return tree
}

func tagFolder(name string, desc any) *treeNode {
	n := &treeNode{typ: "folder", name: name, hasName: true, hasDescription: true}
	if jsrt.Truthy(desc) {
		n.description = desc
	} else {
		n.description = ""
	}
	return n
}

func (ctx *context) treeFromTags(is32 bool) *graph {
	tree := newRoot()
	tags := ctx.openapi.Value("tags")
	tagsByName := jsonv.NewObject()
	tagDesc := jsonv.NewObject()
	for _, t := range iterValues(tags) {
		if name, ok := jsrt.Prop(t, "name").(string); ok && jsrt.Truthy(t) {
			tagsByName.Set(name, t)
			tagDesc.Set(name, jsrt.Prop(t, "description"))
		}
	}
	getParent := func(tag string) (string, bool) {
		if !is32 {
			return "", false
		}
		p, ok := jsrt.Prop(tagsByName.Value(tag), "parent").(string)
		if ok && tagsByName.Has(p) {
			return p, true
		}
		return "", false
	}
	ensure := func(tagV any) string {
		tag := jsrt.ToString(tagV)
		var chain []string
		if _, isStr := tagV.(string); isStr {
			chain = resolveTagParentChain(tag, getParent)
		}
		parentID := "root:collection"
		nodeID := "path:" + tag
		for i, ancestor := range chain {
			if i == 0 {
				nodeID = "path:" + ancestor
			} else {
				enc, _ := jsonv.Stringify(toAnyStrings(chain[:i+1]))
				nodeID = "tag-chain:" + enc
			}
			if !tree.hasNode(nodeID) {
				tree.setNode(nodeID, tagFolder(ancestor, tagDesc.Value(ancestor)))
				tree.setEdge(parentID, nodeID)
			}
			parentID = nodeID
		}
		return nodeID
	}
	for _, tag := range tagDesc.Keys() {
		ensure(tag)
	}
	paths := ctx.openapi.Value("paths")
	for _, path := range jsrt.Keys(paths) {
		methods := ctx.resolvePathItem(jsrt.Prop(paths, path))
		for _, op := range pathItemOperations(methods, standardMethods, is32) {
			if !ctx.opts.IncludeDeprecated && deprecated(op.op) {
				continue
			}
			opTags := jsrt.Prop(op.op, "tags")
			if jsrt.Truthy(opTags) && jsrt.ToNumber(jsrt.Prop(opTags, "length")) > 0 {
				for _, t := range iterValues(opTags) {
					folderID := ensure(t)
					reqID := folderID + ":" + path + ":" + op.method
					tree.setNode(reqID, &treeNode{typ: "request", path: path, method: op.method, requestMethod: op.requestMethod})
					tree.setEdge(folderID, reqID)
				}
				continue
			}
			reqID := "path:" + path + ":" + op.method
			tree.setNode(reqID, &treeNode{typ: "request", path: path, method: op.method, requestMethod: op.requestMethod})
			tree.setEdge("root:collection", reqID)
		}
	}
	return tree
}

func (ctx *context) treeFromNestedTags(is32 bool) *graph {
	tree := newRoot()
	tagDesc := jsonv.NewObject()
	for _, t := range iterValues(ctx.openapi.Value("tags")) {
		tagDesc.Set(jsrt.ToString(jsrt.Prop(t, "name")), jsrt.Prop(t, "description"))
	}
	paths := ctx.openapi.Value("paths")
	for _, path := range jsrt.Keys(paths) {
		methods := ctx.resolvePathItem(jsrt.Prop(paths, path))
		for _, op := range pathItemOperations(methods, standardMethods, is32) {
			if !ctx.opts.IncludeDeprecated && deprecated(op.op) {
				continue
			}
			opTags := jsrt.Prop(op.op, "tags")
			if jsrt.Truthy(opTags) && jsrt.ToNumber(jsrt.Prop(opTags, "length")) > 0 {
				parentID := "root:collection"
				var names []string
				for _, t := range iterValues(opTags) {
					names = append(names, jsrt.ToString(t))
				}
				for i, tag := range names {
					cur := "path:" + strings.Join(names[:i+1], ":")
					if !tree.hasNode(cur) {
						tree.setNode(cur, tagFolder(tag, tagDesc.Value(tag)))
						tree.setEdge(parentID, cur)
					}
					parentID = cur
				}
				reqID := "request:" + path + ":" + op.method
				tree.setNode(reqID, &treeNode{typ: "request", path: path, method: op.method, requestMethod: op.requestMethod})
				tree.setEdge(parentID, reqID)
				continue
			}
			reqID := "path:" + path + ":" + op.method
			tree.setNode(reqID, &treeNode{typ: "request", path: path, method: op.method, requestMethod: op.requestMethod})
			tree.setEdge("root:collection", reqID)
		}
	}
	return tree
}

func (ctx *context) webhookEndpoints(tree *graph, is32 bool) {
	webhooks := ctx.openapi.Value("webhooks")
	if !jsrt.IsEmpty(webhooks) {
		tree.setNode("path~webhook:folder", &treeNode{typ: "webhook~folder", name: "webhook~folder", hasName: true, path: "webhook~folder", hasDescription: true, description: ""})
		tree.setEdge("root:collection", "path~webhook:folder")
	}
	for _, path := range jsrt.Keys(webhooks) {
		methods := ctx.resolvePathItem(jsrt.Prop(webhooks, path))
		for _, op := range pathItemOperations(methods, standardMethods, is32) {
			if !ctx.opts.IncludeDeprecated && deprecated(op.op) {
				continue
			}
			id := "path~webhook:" + path + ":" + op.method
			tree.setNode(id, &treeNode{typ: "webhook~request", path: path, method: op.method, requestMethod: op.requestMethod})
			tree.setEdge("path~webhook:folder", id)
		}
	}
}

// resolveTagParentChain is oas32Utils.resolveTagParentChain.
func resolveTagParentChain(tag string, getParent func(string) (string, bool)) []string {
	var chain []string
	seen := map[string]bool{}
	cursor, ok := tag, true
	for ok && cursor != "" {
		if seen[cursor] {
			return []string{tag}
		}
		seen[cursor] = true
		chain = append([]string{cursor}, chain...)
		cursor, ok = getParent(cursor)
	}
	return chain
}

func toAnyStrings(s []string) []any {
	out := make([]any, len(s))
	for i, e := range s {
		out[i] = e
	}
	return out
}

// iterValues is the values lodash forEach visits: array elements, object values, or the
// characters of a string.
func iterValues(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case *jsonv.Object:
		var out []any
		for _, k := range x.Keys() {
			out = append(out, x.Value(k))
		}
		return out
	case string:
		var out []any
		for _, k := range jsrt.Keys(x) {
			out = append(out, jsrt.Prop(x, k))
		}
		return out
	}
	return nil
}
