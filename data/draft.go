package data

// Drafts: a port of the parts of mutative 1.3 that record updates use. An update function
// changes a draft of the record; the changes become patches (and inverse patches) the
// way mutative generates them, including their order: nested drafts are finalized before
// their parents, the latest created first.

import (
	"fmt"
	"strconv"
)

// Patch is a change of a record.
type Patch struct {
	Op    string // "replace", "add" or "remove"
	Path  []any  // property names, and ints for array indices
	Value any
}

type assignedMap struct {
	keys   []string
	values map[string]bool
}

func (m *assignedMap) set(k string, v bool) {
	if m.values == nil {
		m.values = map[string]bool{}
	}
	if _, ok := m.values[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.values[k] = v
}

func (m *assignedMap) get(k string) (bool, bool) {
	v, ok := m.values[k]
	return v, ok
}

func (m *assignedMap) delete(k string) {
	if _, ok := m.values[k]; !ok {
		return
	}
	delete(m.values, k)
	for i, x := range m.keys {
		if x == k {
			m.keys = append(m.keys[:i:i], m.keys[i+1:]...)
			return
		}
	}
}

func (m *assignedMap) size() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

type finalities struct {
	draft []func(patches, inverse *[]Patch)
}

// dnode is a draft (mutative's ProxyDraft).
type dnode struct {
	isArray   bool
	original  any // *Object, []any or *Record
	copyObj   *Object
	copyArr   []any
	hasCopy   bool
	parent    *dnode
	key       any // string, or int under arrays
	hasKey    bool
	assigned  *assignedMap
	operated  bool
	finalized bool
	fin       *finalities
	// callbacks finalize the places this draft was assigned to.
	callbacks []func(patches, inverse *[]Patch)
}

func newDraft(original any, parent *dnode, key any, fin *finalities) *dnode {
	n := &dnode{original: original, parent: parent, fin: fin}
	_, n.isArray = arrayItems(original)
	if parent != nil {
		n.key = key
		if parent.isArray {
			if i, ok := arrayIndex(key); ok {
				n.key = i
			}
		}
		n.hasKey = true
		fin.draft = append(fin.draft, func(patches, inverse *[]Patch) {
			// Whatever draft holds the key now is finalized there (it may be another one,
			// moved in by a splice).
			d, _ := parent.slot(n.key)
			if dn, ok := d.(*dnode); ok {
				updated := dn.original
				if dn.operated {
					updated = dn.value()
				}
				dn.finalizePatches(patches, inverse)
				parent.setSlot(n.key, updated)
			}
			for _, cb := range n.callbacks {
				cb(patches, inverse)
			}
		})
	} else {
		fin.draft = append(fin.draft, func(patches, inverse *[]Patch) {
			n.finalizePatches(patches, inverse)
		})
	}
	return n
}

func (n *dnode) copyValue() any {
	if n.isArray {
		return n.copyArr
	}
	return n.copyObj
}

// value is getValue: the copy, or the original when there is none.
func (n *dnode) value() any {
	if n.hasCopy {
		return n.copyValue()
	}
	return n.original
}

// slot reads the latest value at key without drafting it.
func (n *dnode) slot(key any) (any, bool) {
	if !n.hasCopy {
		return prop(n.original, key)
	}
	if n.isArray {
		return prop(n.copyArr, key)
	}
	v, ok := n.copyObj.Get(keyString(key))
	return v, ok && !isUndefined(v)
}

func (n *dnode) hasLatest(key any) bool {
	if !n.hasCopy {
		return hasOwn(n.original, key)
	}
	return hasOwn(n.copyValue(), key)
}

func (n *dnode) setSlot(key any, v any) {
	if n.isArray {
		if keyString(key) == "length" {
			n.copyArr = setLength(n.copyArr, v)
			return
		}
		i, _ := arrayIndex(key)
		n.copyArr = setIndex(n.copyArr, i, v)
		return
	}
	n.copyObj.Set(keyString(key), v)
}

func setLength(arr []any, v any) []any {
	l := int(numberOf(v))
	if l < 0 {
		l = 0
	}
	if l <= len(arr) {
		return arr[:l]
	}
	for len(arr) < l {
		arr = append(arr, undefined)
	}
	return arr
}

func numberOf(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

// shallowCopy copies own enumerable data: getters are read, primary keys are dropped.
func shallowCopy(original any) (obj *Object, arr []any) {
	if items, ok := arrayItems(original); ok {
		out := newArray(len(items))
		copy(out, items)
		return nil, out
	}
	o := &Object{}
	for _, k := range ownKeys(original) {
		v, _ := prop(original, k)
		o.Set(k, v)
	}
	return o, nil
}

func (n *dnode) ensureShallowCopy() {
	if n.hasCopy {
		return
	}
	n.copyObj, n.copyArr = shallowCopy(n.original)
	if n.isArray && n.copyArr == nil {
		n.copyArr = newArray(0)
	}
	n.hasCopy = true
}

func (n *dnode) markChanged() {
	if n.assigned == nil {
		n.assigned = &assignedMap{}
	}
	if !n.operated {
		n.operated = true
		if n.parent != nil {
			n.parent.markChanged()
		}
	}
}

// get is the proxy's get trap: draftable values of the original are drafted on access.
func (n *dnode) get(key any) any {
	if s, ok := n.slot(key); ok {
		if dn, isDraft := s.(*dnode); isDraft {
			return dn
		}
	}
	if !n.hasLatest(key) {
		return undefined
	}
	value, _ := n.slot(key)
	if n.finalized || !isDraftableValue(value) {
		return value
	}
	orig, _ := prop(n.original, key)
	if strictEqual(value, orig) {
		n.ensureShallowCopy()
		child := newDraft(orig, n, key, n.fin)
		n.setSlot(child.key, child)
		return child
	}
	return value
}

// set is the proxy's set trap.
func (n *dnode) set(key any, value any) {
	ks := keyString(key)
	if n.isArray && ks != "length" {
		if _, ok := arrayIndex(key); !ok {
			panic(&Error{Message: "Only supports setting array indices and the 'length' property."})
		}
	}
	if !n.hasCopy {
		if r, ok := n.original.(*Record); ok {
			if o, isObj := r.value.(*Object); isObj {
				if rel, isRel := o.Value(ks).(*Relation); isRel {
					rel.set()
				}
			}
		}
	}
	current, _ := n.slot(key)
	if !n.hasLatest(key) {
		current = undefined
	}
	if dn, ok := current.(*dnode); ok && objectIs(dn.original, value) {
		n.setSlot(key, value)
		if n.assigned == nil {
			n.assigned = &assignedMap{}
		}
		n.assigned.set(ks, false)
		return
	}
	if objectIs(value, current) && (!isUndefined(value) || hasOwn(n.original, key)) {
		return
	}
	n.ensureShallowCopy()
	n.markChanged()
	orig, _ := prop(n.original, key)
	if hasOwn(n.original, key) && objectIs(value, orig) {
		n.assigned.delete(ks)
	} else {
		n.assigned.set(ks, true)
	}
	n.setSlot(key, value)
	n.markFinalization(key, value)
}

// markFinalization: a draft assigned to another place is finalized there too.
func (n *dnode) markFinalization(key any, value any) {
	dn, ok := value.(*dnode)
	if !ok {
		return
	}
	if n.isArray {
		if i, isIdx := arrayIndex(key); isIdx {
			key = i
		}
	}
	dn.callbacks = append(dn.callbacks, func(patches, inverse *[]Patch) {
		cur, _ := n.slot(key)
		if objectIs(cur, dn) {
			updated := dn.original
			if dn.hasCopy {
				updated = dn.copyValue()
			}
			n.finalizePatches(patches, inverse)
			n.setSlot(key, updated)
		}
	})
}

// deleteProperty is the proxy's deleteProperty trap.
func (n *dnode) deleteProperty(key any) {
	if n.isArray {
		n.set(key, undefined)
		return
	}
	ks := keyString(key)
	if orig, ok := prop(n.original, key); (ok && !isUndefined(orig)) || hasOwn(n.original, key) {
		n.ensureShallowCopy()
		n.markChanged()
		n.assigned.set(ks, false)
	} else {
		if n.assigned == nil {
			n.assigned = &assignedMap{}
		}
		n.assigned.delete(ks)
	}
	if n.hasCopy {
		n.copyObj.Delete(ks)
	}
}

func (n *dnode) finalizePatches(patches, inverse *[]Patch) {
	if n.operated && n.assigned.size() > 0 && !n.finalized {
		if patches != nil {
			if base, ok := n.path(); ok {
				n.generatePatches(base, patches, inverse)
			}
		}
		n.finalized = true
	}
}

// path is getPath: nil when the draft is no longer where it was.
func (n *dnode) path() ([]any, bool) {
	var rev []any
	cur := n
	for cur.hasKey {
		// getProxyDraft(slot) is null for primitives and undefined for objects that are
		// not drafts: both a non-draft object and another draft end the path.
		s, _ := cur.parent.slot(cur.key)
		switch x := s.(type) {
		case *dnode:
			if !strictEqual(x.original, cur.original) {
				return nil, false
			}
		case *Object, []any, *Record, nil:
			return nil, false
		}
		if !hasOwn(cur.parent.copyValue(), cur.key) {
			return nil, false
		}
		rev = append(rev, cur.key)
		cur = cur.parent
	}
	path := make([]any, len(rev))
	for i := range rev {
		path[i] = rev[len(rev)-1-i]
	}
	// resolvePath: every step but the last has to be an object.
	var base any = cur.copyValue()
	for i := 0; i < len(path)-1; i++ {
		base = latestOf(base)
		next, _ := prop(base, path[i])
		switch latestOf(next).(type) {
		case *Object, []any, *Record, nil:
		default:
			return nil, false
		}
		base = next
	}
	return path, true
}

func latestOf(v any) any {
	if dn, ok := v.(*dnode); ok {
		return dn.value()
	}
	return v
}

func cloneIfNeeded(v any) any {
	if dn, ok := v.(*dnode); ok {
		return deepClone(dn)
	}
	return v
}

func (n *dnode) generatePatches(base []any, patches, inverse *[]Patch) {
	if n.isArray {
		n.generateArrayPatches(base, patches, inverse)
		return
	}
	for _, key := range n.assigned.keys {
		assigned := n.assigned.values[key]
		origValue, _ := prop(n.original, key)
		value, _ := n.slot(key)
		value = cloneIfNeeded(value)
		op := "replace"
		switch {
		case !assigned:
			op = "remove"
		case !hasOwn(n.original, key):
			op = "add"
		}
		if objectIs(origValue, value) && op == "replace" {
			continue
		}
		path := appendPath(base, key)
		if op == "remove" {
			*patches = append(*patches, Patch{Op: op, Path: path})
		} else {
			*patches = append(*patches, Patch{Op: op, Path: path, Value: value})
		}
		switch op {
		case "add":
			*inverse = append(*inverse, Patch{Op: "remove", Path: path})
		case "remove":
			*inverse = append(*inverse, Patch{Op: "add", Path: path, Value: origValue})
		default:
			*inverse = append(*inverse, Patch{Op: "replace", Path: path, Value: origValue})
		}
	}
}

func (n *dnode) generateArrayPatches(base []any, patches, inverse *[]Patch) {
	original, _ := arrayItems(n.original)
	cp := n.copyArr
	fwd, inv := patches, inverse
	if len(cp) < len(original) {
		original, cp = cp, original
		fwd, inv = inv, fwd
	}
	for i := 0; i < len(original); i++ {
		if a, _ := n.assigned.get(strconv.Itoa(i)); a && !strictEqual(cp[i], original[i]) {
			path := appendPath(base, i)
			*fwd = append(*fwd, Patch{Op: "replace", Path: path, Value: cloneIfNeeded(cp[i])})
			*inv = append(*inv, Patch{Op: "replace", Path: path, Value: cloneIfNeeded(original[i])})
		}
	}
	for i := len(original); i < len(cp); i++ {
		*fwd = append(*fwd, Patch{Op: "add", Path: appendPath(base, i), Value: cloneIfNeeded(cp[i])})
	}
	if len(original) < len(cp) {
		*inv = append(*inv, Patch{Op: "replace", Path: appendPath(base, "length"), Value: float64(len(original))})
	}
}

func appendPath(base []any, key any) []any {
	out := make([]any, len(base)+1)
	copy(out, base)
	out[len(base)] = key
	return out
}

// produce is mutative's create(base, recipe, { enablePatches: true }).
func produce(base any, recipe func(*Draft)) (state any, patches, inverse []Patch) {
	fin := &finalities{}
	root := newDraft(base, nil, nil, fin)
	recipe(&Draft{root: root})
	if root.operated {
		patches, inverse = []Patch{}, []Patch{}
		for len(fin.draft) > 0 {
			f := fin.draft[len(fin.draft)-1]
			fin.draft = fin.draft[:len(fin.draft)-1]
			f(&patches, &inverse)
		}
		return resolveDrafts(root.copyValue()), patches, inverse
	}
	return base, []Patch{}, []Patch{}
}

// resolveDrafts replaces drafts left in a finalized state with their values.
func resolveDrafts(v any) any {
	switch x := v.(type) {
	case *dnode:
		return resolveDrafts(x.value())
	case *Object:
		for _, k := range x.Keys() {
			if e := x.Value(k); containsDraft(e) {
				x.Set(k, resolveDrafts(e))
			}
		}
	case []any:
		for i, e := range x {
			if containsDraft(e) {
				x[i] = resolveDrafts(e)
			}
		}
	}
	return v
}

func containsDraft(v any) bool {
	switch x := v.(type) {
	case *dnode:
		return true
	case *Object:
		for _, k := range x.Keys() {
			if containsDraft(x.Value(k)) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if containsDraft(e) {
				return true
			}
		}
	}
	return false
}

// applyPatches is mutative's apply: a new state with the patches applied.
func applyPatches(state any, patches []Patch) any {
	out, _, _ := produce(state, func(d *Draft) {
		for _, p := range patches {
			var t target = d.rootTarget()
			for i := 0; i < len(p.Path)-1; i++ {
				next, ok := t.child(p.Path[i])
				if !ok {
					panic(fmt.Errorf("Cannot apply patch at '%s'.", joinSlash(p.Path)))
				}
				t = next
			}
			key := p.Path[len(p.Path)-1]
			value := deepClone(p.Value)
			switch p.Op {
			case "replace":
				t.set(key, value)
			case "add":
				if t.isArray() {
					i, _ := arrayIndex(key)
					splice(t, i, 0, value)
				} else {
					t.set(key, value)
				}
			case "remove":
				if t.isArray() {
					i, _ := arrayIndex(key)
					splice(t, i, 1)
				} else {
					t.del(key)
				}
			}
		}
	})
	return out
}

func joinSlash(path []any) string {
	s := ""
	for i, k := range path {
		if i > 0 {
			s += "/"
		}
		s += keyString(k)
	}
	return s
}

// target is a container an update function changes: a draft, or a plain value assigned
// earlier in the same update (changed in place, as JavaScript would).
type target interface {
	get(key any) any
	set(key any, v any)
	del(key any)
	has(key any) bool
	length() int
	isArray() bool
	child(key any) (target, bool)
}

type draftTarget struct{ n *dnode }

func (t draftTarget) get(key any) any  { return t.n.get(key) }
func (t draftTarget) set(key, v any)   { t.n.set(key, v) }
func (t draftTarget) del(key any)      { t.n.deleteProperty(key) }
func (t draftTarget) has(key any) bool { return t.n.hasLatest(key) }
func (t draftTarget) isArray() bool    { return t.n.isArray }
func (t draftTarget) length() int {
	if t.n.hasCopy {
		return len(t.n.copyArr)
	}
	items, _ := arrayItems(t.n.original)
	return len(items)
}
func (t draftTarget) child(key any) (target, bool) {
	return targetOf(t.n.get(key), func(v []any) { t.n.setSlot(key, v) })
}

type objectTarget struct{ o *Object }

func (t objectTarget) get(key any) any {
	v, _ := getOwn(t.o, keyString(key))
	return v
}
func (t objectTarget) set(key, v any)   { t.o.Set(keyString(key), v) }
func (t objectTarget) del(key any)      { t.o.Delete(keyString(key)) }
func (t objectTarget) has(key any) bool { return t.o.Has(keyString(key)) }
func (t objectTarget) isArray() bool    { return false }
func (t objectTarget) length() int      { return 0 }
func (t objectTarget) child(key any) (target, bool) {
	return targetOf(t.get(key), func(v []any) { t.o.Set(keyString(key), v) })
}

type arrayTarget struct {
	arr []any
	put func([]any)
}

func (t *arrayTarget) get(key any) any {
	v, _ := prop(t.arr, key)
	return v
}
func (t *arrayTarget) set(key, v any) {
	if keyString(key) == "length" {
		t.arr = setLength(t.arr, v)
	} else if i, ok := arrayIndex(key); ok {
		t.arr = setIndex(t.arr, i, v)
	} else {
		return
	}
	t.put(t.arr)
}
func (t *arrayTarget) del(key any) {
	if i, ok := arrayIndex(key); ok && i < len(t.arr) {
		t.arr[i] = undefined
	}
}
func (t *arrayTarget) has(key any) bool { return hasOwn(t.arr, key) }
func (t *arrayTarget) isArray() bool    { return true }
func (t *arrayTarget) length() int      { return len(t.arr) }
func (t *arrayTarget) child(key any) (target, bool) {
	i, _ := arrayIndex(key)
	return targetOf(t.get(key), func(v []any) { t.arr[i] = v; t.put(t.arr) })
}

func targetOf(v any, put func([]any)) (target, bool) {
	switch x := v.(type) {
	case *dnode:
		return draftTarget{x}, true
	case *Object:
		return objectTarget{x}, true
	case []any:
		return &arrayTarget{arr: x, put: put}, true
	case *Record:
		switch root := x.value.(type) {
		case *Object:
			return objectTarget{root}, true
		case []any:
			return &arrayTarget{arr: root, put: func(v []any) { x.value = v }}, true
		}
	}
	return nil, false
}

// splice is Array.prototype.splice over a target, through its traps.
func splice(t target, start, deleteCount int, items ...any) []any {
	l := t.length()
	if start < 0 {
		start += l
		if start < 0 {
			start = 0
		}
	} else if start > l {
		start = l
	}
	if deleteCount < 0 {
		deleteCount = 0
	}
	if deleteCount > l-start {
		deleteCount = l - start
	}
	deleted := make([]any, deleteCount)
	for k := 0; k < deleteCount; k++ {
		if t.has(start + k) {
			deleted[k] = currentValue(t.get(start + k))
		}
	}
	n := len(items)
	if n < deleteCount {
		for k := start; k < l-deleteCount; k++ {
			from, to := k+deleteCount, k+n
			if t.has(from) {
				t.set(to, t.get(from))
			} else {
				t.del(to)
			}
		}
		for k := l; k > l-deleteCount+n; k-- {
			t.del(k - 1)
		}
	} else if n > deleteCount {
		for k := l - deleteCount; k > start; k-- {
			from, to := k+deleteCount-1, k+n-1
			if t.has(from) {
				t.set(to, t.get(from))
			} else {
				t.del(to)
			}
		}
	}
	for i, item := range items {
		t.set(start+i, item)
	}
	t.set("length", float64(l-deleteCount+n))
	return deleted
}

// currentValue is mutative's current: drafts are replaced with their latest values.
func currentValue(v any) any {
	switch x := v.(type) {
	case *dnode:
		if !x.operated && !x.hasCopy {
			return x.original
		}
		if !x.hasCopy {
			return x.original
		}
		if x.isArray {
			return currentValue(x.copyArr)
		}
		return currentValue(x.copyObj)
	case *Object:
		var out *Object
		for i, k := range x.Keys() {
			e := x.Value(k)
			c := currentValue(e)
			if out == nil {
				if _, isDraft := e.(*dnode); !isDraft && strictEqualOrSame(e, c) {
					continue
				}
				out = &Object{}
				for _, pk := range x.Keys()[:i] {
					out.Set(pk, x.Value(pk))
				}
			}
			out.Set(k, c)
		}
		if out == nil {
			return x
		}
		return out
	case []any:
		var out []any
		for i, e := range x {
			c := currentValue(e)
			if out == nil {
				if _, isDraft := e.(*dnode); !isDraft && strictEqualOrSame(e, c) {
					continue
				}
				out = append(newArray(0), x[:i]...)
			}
			out = append(out, c)
		}
		if out == nil {
			return x
		}
		return out
	}
	return v
}

func strictEqualOrSame(a, b any) bool {
	if _, ok := a.(float64); ok {
		return true
	}
	return strictEqual(a, b) || !isDraftableValue(a)
}

// Draft is the record an update function changes. Paths are dot-separated property names
// ("address.city", "posts.0.title"); "" is the record itself (for array records).
type Draft struct {
	root *dnode
}

func (d *Draft) rootTarget() target { return draftTarget{d.root} }

// Get returns the current value at path (nil when it is missing). Values it returns must
// not be changed in place: use Set.
func (d *Draft) Get(path string) any {
	v, _ := d.Lookup(path)
	if isUndefined(v) {
		return nil
	}
	return v
}

// Lookup returns the current value at path and whether it is defined.
func (d *Draft) Lookup(path string) (any, bool) {
	return d.LookupPath(ParsePath(path))
}

// LookupPath is Lookup with the path as property names and indices.
func (d *Draft) LookupPath(path []any) (any, bool) {
	var cur any = d.root
	for _, k := range path {
		var next any
		var ok bool
		if dn, isDraft := cur.(*dnode); isDraft {
			next, ok = dn.slot(k)
		} else {
			next, ok = prop(cur, k)
		}
		if !ok {
			return undefined, false
		}
		cur = next
	}
	v := currentValue(cur)
	switch x := v.(type) {
	case *Record:
		return x, true
	case []any:
		// Appending to the result must not write into the draft.
		return x[:len(x):len(x)], true
	}
	return v, !isUndefined(v)
}

// Set assigns value at path, like draft.a.b = value.
func (d *Draft) Set(path string, value any) { d.SetPath(ParsePath(path), value) }

// SetPath is Set with the path as property names and indices.
func (d *Draft) SetPath(path []any, value any) {
	if len(path) == 0 {
		panic(&TypeError{Message: "Cannot assign to the draft itself"})
	}
	key := path[len(path)-1]
	t := d.container(path[:len(path)-1], func(v any) string {
		if isNullish(v) {
			return fmt.Sprintf("Cannot set properties of %s (setting '%s')", typeName(v), keyString(key))
		}
		return fmt.Sprintf("Cannot create property '%s' on %s", keyString(key), describe(v))
	})
	t.set(key, normalize(value))
}

// Delete deletes the property at path (an array item becomes undefined, like delete).
func (d *Draft) Delete(path string) { d.DeletePath(ParsePath(path)) }

// DeletePath is Delete with the path as property names and indices.
func (d *Draft) DeletePath(path []any) {
	if len(path) == 0 {
		return
	}
	key := path[len(path)-1]
	t := d.container(path[:len(path)-1], func(v any) string {
		if isNullish(v) {
			return "Cannot convert undefined or null to object"
		}
		return fmt.Sprintf("Cannot delete property '%s' of %s", keyString(key), describe(v))
	})
	t.del(key)
}

// Push appends items to the array at path and returns its new length.
func (d *Draft) Push(path string, items ...any) int { return d.PushPath(ParsePath(path), items...) }

// PushPath is Push with the path as property names and indices.
func (d *Draft) PushPath(path []any, items ...any) int {
	t := d.array(path, "push")
	l := t.length()
	for i, item := range items {
		t.set(l+i, normalize(item))
	}
	t.set("length", float64(l+len(items)))
	return l + len(items)
}

// Splice is Array.prototype.splice on the array at path; it returns the removed items.
func (d *Draft) Splice(path string, start, deleteCount int, items ...any) []any {
	return d.SplicePath(ParsePath(path), start, deleteCount, items...)
}

// SplicePath is Splice with the path as property names and indices.
func (d *Draft) SplicePath(path []any, start, deleteCount int, items ...any) []any {
	t := d.array(path, "splice")
	norm := make([]any, len(items))
	for i, item := range items {
		norm[i] = normalize(item)
	}
	return splice(t, start, deleteCount, norm...)
}

func (d *Draft) array(path []any, method string) target {
	var t target
	var v any
	if len(path) == 0 {
		t = d.rootTarget()
	} else {
		parent := d.container(path[:len(path)-1], nil)
		key := path[len(path)-1]
		v = parent.get(key)
		if isNullish(v) {
			panic(&TypeError{Message: fmt.Sprintf("Cannot read properties of %s (reading '%s')", typeName(v), method)})
		}
		t, _ = parent.child(key)
	}
	if t == nil || !t.isArray() {
		panic(&TypeError{Message: fmt.Sprintf("draft.%s.%s is not a function", pathString(path), method)})
	}
	return t
}

// container walks to the object at path, as draft.a.b does; missing intermediate values
// fail like property reads in JavaScript, and a value that is not an object fails with
// the message fail makes.
func (d *Draft) container(path []any, fail func(v any) string) target {
	var t target = d.rootTarget()
	for i, k := range path {
		next, ok := t.child(k)
		if !ok {
			v := t.get(k)
			if i == len(path)-1 && fail != nil {
				panic(&TypeError{Message: fail(v)})
			}
			if i < len(path)-1 && isNullish(v) {
				panic(&TypeError{Message: fmt.Sprintf("Cannot read properties of %s (reading '%s')", typeName(v), keyString(path[i+1]))})
			}
			if fail != nil {
				panic(&TypeError{Message: fail(v)})
			}
			panic(&TypeError{Message: fmt.Sprintf("Cannot read properties of %s (reading '%s')", typeName(v), keyString(k))})
		}
		t = next
	}
	return t
}

func describe(v any) string {
	switch x := v.(type) {
	case string:
		return "string '" + x + "'"
	case float64:
		return "number '" + keyString(jsString(x)) + "'"
	case bool:
		return fmt.Sprintf("boolean '%v'", x)
	}
	return fmt.Sprint(v)
}

// Len is the length of the array at path.
func (d *Draft) Len(path string) int {
	v, _ := d.Lookup(path)
	items, _ := arrayItems(v)
	return len(items)
}

// setCreating is es-toolkit's set: missing objects along the path are created.
func (d *Draft) setCreating(path []any, value any) {
	var t target = d.rootTarget()
	for i, k := range path[:len(path)-1] {
		next, ok := t.child(k)
		if !ok {
			var fresh any = &Object{}
			if _, isIdx := arrayIndex(path[i+1]); isIdx {
				fresh = newArray(0)
			}
			t.set(k, fresh)
			next, _ = t.child(k)
		}
		t = next
	}
	t.set(path[len(path)-1], value)
}

func typeName(v any) string {
	if v == nil {
		return "null"
	}
	if isUndefined(v) {
		return "undefined"
	}
	return fmt.Sprint(v)
}
