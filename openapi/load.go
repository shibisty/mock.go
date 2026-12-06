package openapi

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"mock/internal/jsonv"
)

// parseDocument parses an OpenAPI document (YAML or JSON) the way Prism's loader does:
// @stoplight/yaml with the YAML 1.2 core schema, duplicate keys rejected, merge keys off.
func parseDocument(data []byte) (any, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("openapi: parse document: %w", err)
	}
	if root.Kind == 0 || len(root.Content) == 0 {
		return nil, errors.New("openapi: empty document")
	}
	return yamlValue(root.Content[0], 0)
}

var (
	yamlInt   = regexp.MustCompile(`^[-+]?[0-9]+$|^0o[0-7]+$|^0x[0-9a-fA-F]+$`)
	yamlFloat = regexp.MustCompile(`^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$`)
	yamlInf   = regexp.MustCompile(`^[-+]?(\.inf|\.Inf|\.INF)$`)
)

func yamlValue(n *yaml.Node, depth int) (any, error) {
	if depth > 1000 {
		return nil, errors.New("openapi: document nested too deeply")
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return yamlValue(n.Content[0], depth+1)
	case yaml.AliasNode:
		return yamlValue(n.Alias, depth+1)
	case yaml.MappingNode:
		o := jsonv.NewObject()
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			for k.Kind == yaml.AliasNode {
				k = k.Alias
			}
			if k.Kind != yaml.ScalarNode {
				continue // non-scalar keys are reported and skipped
			}
			key := jsonv.ToString(yamlScalar(k))
			if seen[key] {
				return nil, fmt.Errorf("openapi: parse document: duplicate YAML mapping key %q at line %d", key, k.Line)
			}
			seen[key] = true
			v, err := yamlValue(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			o.Set(key, v)
		}
		return o, nil
	case yaml.SequenceNode:
		a := make([]any, len(n.Content))
		for i, c := range n.Content {
			v, err := yamlValue(c, depth+1)
			if err != nil {
				return nil, err
			}
			a[i] = v
		}
		return a, nil
	case yaml.ScalarNode:
		return yamlScalar(n), nil
	}
	return nil, nil
}

// yamlScalar is @stoplight/yaml-ast-parser's determineScalarType followed by the value
// conversion of parseWithPointers.
func yamlScalar(n *yaml.Node) any {
	if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return n.Value
	}
	if n.Style&yaml.TaggedStyle != 0 && n.Tag == "!!str" {
		return n.Value
	}
	v := n.Value
	switch v {
	case "null", "Null", "NULL", "~", "":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	case ".nan", ".NaN", ".NAN":
		return math.NaN()
	}
	if yamlInt.MatchString(v) {
		return yamlInteger(v)
	}
	if yamlInf.MatchString(v) {
		if v[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	if yamlFloat.MatchString(v) {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return math.Inf(1)
		}
		return f
	}
	return v
}

func yamlInteger(v string) float64 {
	sign := 1.0
	switch v[0] {
	case '-':
		sign, v = -1, v[1:]
	case '+':
		v = v[1:]
	}
	base := 10
	switch {
	case strings.HasPrefix(v, "0x"):
		base, v = 16, v[2:]
	case strings.HasPrefix(v, "0o"):
		base, v = 8, v[2:]
	}
	if base == 10 {
		f, _ := strconv.ParseFloat(v, 64)
		return sign * f
	}
	var f float64
	for _, c := range v {
		d, _ := strconv.ParseUint(string(c), base, 8)
		f = float64(f*float64(base)) + float64(d) // no FMA on arm64
	}
	return sign * f
}

// dereferencer is @stoplight/json-schema-ref-parser's dereference() for a single document:
// every local $ref is replaced by the value it points at (shared, as JavaScript shares the
// object), extended $refs are merged, and circular references are left in place.
type dereferencer struct {
	root  any
	cache map[string]derefResult
}

type derefResult struct {
	circular bool
	value    any
}

const docPath = "doc"

func dereference(root any) (any, error) {
	d := &dereferencer{root: root, cache: map[string]derefResult{}}
	res, err := d.crawl(root, docPath+"#", "#", nil)
	if err != nil {
		return nil, err
	}
	return res.value, nil
}

func isRef(v any) (*jsonv.Object, string, bool) {
	o, ok := v.(*jsonv.Object)
	if !ok {
		return nil, "", false
	}
	s, ok := o.Value("$ref").(string)
	if !ok || s == "" {
		return nil, "", false
	}
	return o, s, true
}

func containsObj(parents []*jsonv.Object, v any) bool {
	o, ok := v.(*jsonv.Object)
	if !ok {
		return false
	}
	for _, p := range parents {
		if p == o {
			return true
		}
	}
	return false
}

func (d *dereferencer) crawl(obj any, path, pathFromRoot string, parents []*jsonv.Object) (derefResult, error) {
	res := derefResult{value: obj}
	switch x := obj.(type) {
	case *jsonv.Object:
		parents = append(parents, x)
		if _, _, ok := isRef(x); ok {
			r, err := d.derefRef(x, path, pathFromRoot, parents)
			if err != nil {
				return res, err
			}
			return r, nil
		}
		for _, key := range append([]string(nil), x.Keys()...) {
			value := x.Value(key)
			kp, kpr := pointerJoin(path, key), pointerJoin(pathFromRoot, key)
			circular := false
			if _, _, ok := isRef(value); ok {
				r, err := d.derefRef(value.(*jsonv.Object), kp, kpr, parents)
				if err != nil {
					return res, err
				}
				circular = r.circular
				x.Set(key, r.value)
			} else if !containsObj(parents, value) {
				r, err := d.crawl(value, kp, kpr, parents)
				if err != nil {
					return res, err
				}
				circular = r.circular
				x.Set(key, r.value)
			} else {
				circular = true
			}
			res.circular = res.circular || circular
		}
	case []any:
		for i, value := range x {
			key := strconv.Itoa(i)
			kp, kpr := pointerJoin(path, key), pointerJoin(pathFromRoot, key)
			circular := false
			if _, _, ok := isRef(value); ok {
				r, err := d.derefRef(value.(*jsonv.Object), kp, kpr, parents)
				if err != nil {
					return res, err
				}
				circular = r.circular
				x[i] = r.value
			} else if !containsObj(parents, value) {
				r, err := d.crawl(value, kp, kpr, parents)
				if err != nil {
					return res, err
				}
				circular = r.circular
				x[i] = r.value
			} else {
				circular = true
			}
			res.circular = res.circular || circular
		}
	}
	return res, nil
}

func (d *dereferencer) derefRef(ref *jsonv.Object, path, pathFromRoot string, parents []*jsonv.Object) (derefResult, error) {
	refPath, err := resolveRefURL(path, ref.Value("$ref").(string))
	if err != nil {
		return derefResult{}, err
	}
	ptr, err := d.resolve(refPath, pathFromRoot)
	if err != nil {
		return derefResult{}, err
	}
	if cached, ok := d.cache[refPath]; ok {
		if ref.Len() > 1 {
			cv, _ := cached.value.(*jsonv.Object)
			merged := cv.Clone()
			for _, k := range ref.Keys() {
				if k != "$ref" && !cv.Has(k) {
					merged.Set(k, ref.Value(k))
				}
			}
			return derefResult{circular: cached.circular, value: merged}, nil
		}
		return cached, nil
	}
	directCircular := ptr.circular
	circular := directCircular || containsObj(parents, ptr.value)
	value := mergeExtendedRef(ref, ptr.value)
	if !circular {
		r, err := d.crawl(value, ptr.path, pathFromRoot, parents)
		if err != nil {
			return derefResult{}, err
		}
		circular = r.circular
		value = r.value
	}
	if directCircular {
		if o, ok := value.(*jsonv.Object); ok {
			o.Set("$ref", pathFromRoot)
		}
	}
	out := derefResult{circular: circular, value: value}
	if ref.Len() == 1 {
		d.cache[refPath] = out
	}
	return out, nil
}

// mergeExtendedRef is $Ref.dereference: a $ref with sibling keys becomes a new object with
// the siblings first and the referenced value's other keys after them.
func mergeExtendedRef(ref *jsonv.Object, resolved any) any {
	ro, ok := resolved.(*jsonv.Object)
	if !ok || ref.Len() <= 1 {
		return resolved
	}
	merged := jsonv.NewObject()
	for _, k := range ref.Keys() {
		if k != "$ref" {
			merged.Set(k, ref.Value(k))
		}
	}
	for _, k := range ro.Keys() {
		if !merged.Has(k) {
			merged.Set(k, ro.Value(k))
		}
	}
	return merged
}

type pointer struct {
	path     string
	value    any
	circular bool
}

// resolve is $Refs._resolve + Pointer.resolve for the single local document.
func (d *dereferencer) resolve(refPath, pathFromRoot string) (*pointer, error) {
	base, _, _ := strings.Cut(refPath, "#")
	if base != docPath {
		return nil, fmt.Errorf("openapi: error resolving $ref pointer %q: external references are not supported", refPath)
	}
	p := &pointer{path: refPath, value: d.root}
	tokens, err := parsePointer(refPath)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(tokens); i++ {
		if ok, err := d.resolveIfRef(p); err != nil {
			return nil, err
		} else if ok {
			p.path = pointerJoin(p.path, tokens[i:]...)
		}
		if o, ok := p.value.(*jsonv.Object); ok && o.Has("$ref") {
			return p, nil
		}
		next, found := child(p.value, tokens[i])
		if !found || next == nil {
			return nil, fmt.Errorf("openapi: missing $ref pointer %q: token %q does not exist", refPath, tokens[i])
		}
		p.value = next
	}
	if _, target, ok := isRef(p.value); !jsonv.Truthy(p.value) || ok && mustResolve(p.path, target, pathFromRoot) {
		if _, err := d.resolveIfRef(p); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func mustResolve(path, target, pathFromRoot string) bool {
	u, err := resolveRefURL(path, target)
	return err != nil || u != pathFromRoot
}

func (d *dereferencer) resolveIfRef(p *pointer) (bool, error) {
	ro, target, ok := isRef(p.value)
	if !ok {
		return false, nil
	}
	refPath, err := resolveRefURL(p.path, target)
	if err != nil {
		return false, err
	}
	if refPath == p.path {
		p.circular = true
		return false, nil
	}
	resolved, err := d.resolve(refPath, p.path)
	if err != nil {
		return false, err
	}
	if ro.Len() > 1 {
		p.value = mergeExtendedRef(ro, resolved.value)
		return false, nil
	}
	p.path = resolved.path
	p.value = resolved.value
	return true, nil
}

func child(v any, token string) (any, bool) {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Get(token)
	case []any:
		i, err := strconv.Atoi(token)
		if err != nil || i < 0 || i >= len(x) || strconv.Itoa(i) != token {
			return nil, false
		}
		return x[i], true
	}
	return nil, false
}

// resolveRefURL resolves a $ref against the current path (url.resolve for the hash-only
// and same-document cases).
func resolveRefURL(path, ref string) (string, error) {
	base, _, _ := strings.Cut(path, "#")
	if strings.HasPrefix(ref, "#") {
		return base + ref, nil
	}
	if r, _, _ := strings.Cut(ref, "#"); r == "" || r == base {
		return base + ref[len(r):], nil
	}
	return "", fmt.Errorf("openapi: error resolving $ref pointer %q: external references are not supported", ref)
}

func parsePointer(path string) ([]string, error) {
	_, frag, _ := strings.Cut(path, "#")
	if frag == "" {
		return nil, nil
	}
	parts := strings.Split(frag, "/")
	for i, p := range parts {
		p = strings.ReplaceAll(p, "~1", "/")
		p = strings.ReplaceAll(p, "~0", "~")
		if u, err := url.PathUnescape(p); err == nil {
			p = u
		}
		parts[i] = p
	}
	if parts[0] != "" {
		return nil, fmt.Errorf("openapi: invalid $ref pointer %q: pointers must begin with \"#/\"", path)
	}
	return parts[1:], nil
}

// pointerJoin is Pointer.join.
func pointerJoin(base string, tokens ...string) string {
	if !strings.Contains(base, "#") {
		base += "#"
	}
	for _, t := range tokens {
		t = strings.ReplaceAll(t, "~", "~0")
		t = strings.ReplaceAll(t, "/", "~1")
		base += "/" + encodeURIComponent(t)
	}
	return base
}

func encodeURIComponent(s string) string {
	const keep = "-_.!~*'()"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// decycle is @stoplight/json's decycle: copies the value into a tree, replacing every
// reference to an object that is still being copied (a cycle) with {"$ref": pointer}.
func decycle(v any) any {
	// The pointer of an object is only computed when a cycle reaches it (path slices are
	// never shared: every append below copies).
	onPath := map[*jsonv.Object][]string{}
	var walk func(v any, path []string) any
	walk = func(v any, path []string) any {
		switch x := v.(type) {
		case *jsonv.Object:
			if p, ok := onPath[x]; ok {
				return jsonv.FromPairs(jsonv.Pair{Key: "$ref", Value: pathToPointer(p)})
			}
			onPath[x] = path
			out := jsonv.NewObject()
			for _, k := range x.Keys() {
				out.Set(k, walk(x.Value(k), append(path[:len(path):len(path)], k)))
			}
			delete(onPath, x)
			return out
		case []any:
			out := make([]any, len(x))
			for i, e := range x {
				out[i] = walk(e, append(path[:len(path):len(path)], strconv.Itoa(i)))
			}
			return out
		}
		return v
	}
	return walk(v, nil)
}

// pathToPointer is @stoplight/json's pathToPointer (a URI fragment identifier).
func pathToPointer(path []string) string {
	if len(path) == 0 {
		return "#"
	}
	parts := make([]string, len(path))
	for i, p := range path {
		p = strings.ReplaceAll(p, "~", "~0")
		p = strings.ReplaceAll(p, "/", "~1")
		parts[i] = encodeURIComponent(p)
	}
	return "#/" + strings.Join(parts, "/")
}

// resolvePointer resolves a local JSON pointer ("#/a/b") against root, the way json-pointer
// does after decodeURIComponent.
func resolvePointer(root any, ref string) (any, bool) {
	if dec, err := url.PathUnescape(ref); err == nil {
		ref = dec
	}
	ref = strings.TrimPrefix(ref, "#")
	if ref == "" {
		return root, true
	}
	if !strings.HasPrefix(ref, "/") {
		return nil, false
	}
	v := root
	for _, t := range strings.Split(ref[1:], "/") {
		t = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
		next, ok := child(v, t)
		if !ok {
			return nil, false
		}
		v = next
	}
	return v, true
}
