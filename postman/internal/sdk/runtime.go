// Package sdk is a port of postman-collection 5.3.1, Postman's Collection SDK: the
// classes that read a collection (v2.0/v2.1 JSON) and write it back with toJSON. Its
// instances are JavaScript objects whose own enumerable properties, in the order they
// were assigned, decide the JSON; Obj keeps them that way.
package sdk

import (
	"crypto/rand"
	"fmt"
	"strings"

	"mock/internal/jsonv"
)

// Undefined is JavaScript's undefined.
var Undefined any = jsonv.Undefined{}

// NewID makes the IDs of properties that require one (uuid.v4).
var NewID = func() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Class is a constructor of the SDK.
type Class struct {
	Name string
	// New builds an instance from a definition (a JSON value or an instance).
	New func(def any) *Obj
	// Create, if set, is used by PropertyList.add instead of New (Header.create).
	Create func(def any) *Obj
	// ToJSON overrides PropertyBase's toJSON.
	ToJSON func(o *Obj) any
	// IndexKey, CaseInsensitive and Multi configure lists of the class.
	IndexKey        string
	CaseInsensitive bool
	Multi           bool
	// Update is the instance's update method (for upsert).
	Update func(o *Obj, def any)
	// ValueOf is the instance's valueOf.
	ValueOf func(o *Obj) any
	// Parse is the class's parse for PropertyList.populate with a string.
	Parse func(s string) []any
	// Factory marks a Type that is a function, not a class (ItemGroup's items).
	Factory bool
}

// Obj is an instance: its own enumerable properties in assignment order, and its parent
// (the hidden __parent).
type Obj struct {
	Class  *Class
	props  *jsonv.Object
	Parent any
}

func newObj(c *Class) *Obj { return &Obj{Class: c, props: jsonv.NewObject()} }

// Get is o[key] (undefined when missing).
func (o *Obj) Get(key string) any {
	if v, ok := o.props.Get(key); ok {
		return v
	}
	return Undefined
}

// Has is _.has(o, key): an own property.
func (o *Obj) Has(key string) bool { return o.props.Has(key) }

// Set is o[key] = v.
func (o *Obj) Set(key string, v any) { o.props.Set(key, v) }

// Delete is delete o[key].
func (o *Obj) Delete(key string) { o.props.Delete(key) }

// Keys are the own enumerable keys.
func (o *Obj) Keys() []string { return o.props.Keys() }

// assign is _.assign(o, pairs...): every value, undefined included.
func (o *Obj) assign(pairs ...jsonv.Pair) {
	for _, p := range pairs {
		o.Set(p.Key, p.Value)
	}
}

// mergeDefined is _.mergeDefined(o, pairs...): the values that are not undefined.
func (o *Obj) mergeDefined(pairs ...jsonv.Pair) {
	for _, p := range pairs {
		if !jsonv.IsUndefined(p.Value) {
			o.Set(p.Key, p.Value)
		}
	}
}

// List is a PropertyList.
type List struct {
	Type            *Class
	Members         []*Obj
	reference       map[string]any // *Obj, or []*Obj for lists with multiple values
	refOrder        []string
	Parent          any
	indexKey        string
	caseInsensitive bool
	multi           bool
}

// NewList is new PropertyList(type, parent, populate).
func NewList(t *Class, parent any, populate any) *List {
	l := &List{Type: t, reference: map[string]any{}, Parent: parent, indexKey: "id"}
	if t.IndexKey != "" {
		l.indexKey = t.IndexKey
	}
	l.caseInsensitive = t.CaseInsensitive
	l.multi = t.Multi
	if jsonv.Truthy(populate) {
		l.Populate(populate)
	}
	return l
}

func (l *List) indexOf(item *Obj) int {
	for i, m := range l.Members {
		if m == item {
			return i
		}
	}
	return -1
}

func (l *List) refKey(v any) (string, bool) {
	if !jsonv.Truthy(v) {
		return "", false
	}
	s := jsonv.ToString(v)
	if s == "" {
		return "", false
	}
	if l.caseInsensitive {
		s = strings.ToLower(s)
	}
	return s, true
}

func (l *List) setRef(k string, v any) {
	if _, ok := l.reference[k]; !ok {
		l.refOrder = append(l.refOrder, k)
	}
	l.reference[k] = v
}

// Insert is insert(item).
func (l *List) Insert(item *Obj) {
	if item == nil {
		return
	}
	dup := l.indexOf(item)
	if pl, ok := item.Parent.(*List); ok && pl != l {
		pl.RemoveItem(item)
	}
	item.Parent = l
	if dup > -1 {
		l.Members = append(l.Members[:dup], l.Members[dup+1:]...)
	}
	l.Members = append(l.Members, item)
	if k, ok := l.refKey(item.Get(l.indexKey)); ok {
		if cur, exists := l.reference[k]; l.multi && exists {
			switch c := cur.(type) {
			case []*Obj:
				l.reference[k] = append(c, item)
			case *Obj:
				l.reference[k] = []*Obj{c, item}
			}
		} else {
			l.setRef(k, item)
		}
	}
}

// Add is add(item).
func (l *List) Add(item any) {
	switch x := item.(type) {
	case nil, jsonv.Undefined:
		return
	case float64:
		if x != x {
			return
		}
	case *Obj:
		if x.Class == l.Type {
			l.Insert(x)
			return
		}
	}
	var o *Obj
	if l.Type.Create != nil {
		o = l.Type.Create(item)
	} else {
		o = l.Type.New(item)
	}
	l.Insert(o)
}

// Populate is populate(items).
func (l *List) Populate(items any) {
	if s, ok := items.(string); ok && l.Type.Parse != nil {
		parsed := l.Type.Parse(s)
		items = any(parsed)
	}
	switch x := items.(type) {
	case []any:
		for _, it := range x {
			l.Add(it)
		}
	case *jsonv.Object:
		if l.Type.Create != nil {
			for _, k := range x.Keys() {
				l.Add(x.Value(k))
			}
			return
		}
		l.Add(x)
	default:
		l.Add(x)
	}
}

// Clear is clear().
func (l *List) Clear() {
	for _, m := range l.Members {
		m.Parent = nil
	}
	l.Members = nil
	l.reference = map[string]any{}
	l.refOrder = nil
}

// Repopulate is repopulate(items).
func (l *List) Repopulate(items any) {
	l.Clear()
	l.Populate(items)
}

// One is one(id).
func (l *List) One(id any) *Obj {
	k := jsonv.ToString(id)
	if l.caseInsensitive {
		k = strings.ToLower(k)
	}
	switch v := l.reference[k].(type) {
	case *Obj:
		return v
	case []*Obj:
		if len(v) > 0 {
			return v[len(v)-1]
		}
	}
	return nil
}

// HasKey is has(key) with one argument.
func (l *List) HasKey(key string) bool {
	if l.caseInsensitive {
		key = strings.ToLower(key)
	}
	switch v := l.reference[key].(type) {
	case *Obj:
		return v != nil
	case []*Obj:
		return len(v) > 0
	}
	return false
}

// Upsert is upsert(item).
func (l *List) Upsert(item any) bool {
	switch item.(type) {
	case nil, jsonv.Undefined:
		return false
	}
	if existing := l.One(getProp(item, l.indexKey)); existing != nil {
		if existing.Class.Update == nil {
			panic("collection: unable to upsert into a list of Type that does not support .update()")
		}
		existing.Class.Update(existing, item)
		return false
	}
	l.Add(item)
	return true
}

// Assimilate is assimilate(source) without pruning.
func (l *List) Assimilate(source any) {
	var members []any
	switch s := source.(type) {
	case *List:
		for _, m := range s.Members {
			members = append(members, m)
		}
	case []any:
		members = s
	default:
		return
	}
	for _, item := range members {
		if !hasProp(item, l.indexKey) {
			continue
		}
		l.Upsert(item)
	}
}

// RemoveItem removes a member.
func (l *List) RemoveItem(item *Obj) {
	l.RemoveFunc(func(m *Obj) bool { return m == item })
}

// RemoveKey is remove(key).
func (l *List) RemoveKey(key string) {
	match := key
	if l.caseInsensitive {
		match = strings.ToLower(key)
	}
	l.RemoveFunc(func(m *Obj) bool {
		id := jsonv.ToString(m.Get(l.indexKey))
		if l.caseInsensitive {
			id = strings.ToLower(id)
		}
		return id == match
	})
}

// RemoveFunc is remove(predicate).
func (l *List) RemoveFunc(pred func(*Obj) bool) {
	var keep []*Obj
	for _, m := range l.Members {
		if !pred(m) {
			keep = append(keep, m)
			continue
		}
		if k, ok := l.refKey(m.Get(l.indexKey)); ok {
			if arr, isArr := l.reference[k].([]*Obj); l.multi && isArr {
				var rest []*Obj
				for _, e := range arr {
					if e != m {
						rest = append(rest, e)
					}
				}
				switch len(rest) {
				case 0:
					delete(l.reference, k)
				case 1:
					l.reference[k] = rest[0]
				default:
					l.reference[k] = rest
				}
			} else {
				delete(l.reference, k)
			}
		}
		m.Parent = nil
	}
	l.Members = keep
}

// Count is count().
func (l *List) Count() int { return len(l.Members) }

// ToJSON is the list's toJSON.
func (l *List) ToJSON() any {
	out := make([]any, 0, len(l.Members))
	for _, m := range l.Members {
		if len(m.Keys()) > 0 {
			out = append(out, m.ToJSON())
		} else {
			out = append(out, jsonv.NewObject())
		}
	}
	return out
}

// getProp is obj[key] for a JSON value or an instance.
func getProp(v any, key string) any {
	switch x := v.(type) {
	case *Obj:
		return x.Get(key)
	case *jsonv.Object:
		return x.Value(key)
	}
	return Undefined
}

// hasProp is _.has(obj, key).
func hasProp(v any, key string) bool {
	switch x := v.(type) {
	case *Obj:
		return x.Has(key)
	case *jsonv.Object:
		return x.Has(key)
	}
	return false
}

// ToJSON is the instance's toJSON.
func (o *Obj) ToJSON() any {
	if o.Class != nil && o.Class.ToJSON != nil {
		return o.Class.ToJSON(o)
	}
	return BaseToJSON(o)
}

// BaseToJSON is PropertyBase.prototype.toJSON: own properties, undefined left out,
// lists under a singular key, instances by their toJSON, other values cloned.
func BaseToJSON(o *Obj) *jsonv.Object {
	out := jsonv.NewObject()
	for _, k := range o.Keys() {
		v := o.Get(k)
		if jsonv.IsUndefined(v) {
			continue
		}
		switch x := v.(type) {
		case *List:
			if strings.HasSuffix(k, "s") {
				k = k[:len(k)-1]
			}
			out.Set(k, x.ToJSON())
		case *Obj:
			out.Set(k, x.ToJSON())
		case *Description:
			out.Set(k, x.ToJSON())
		case string:
			out.Set(k, x)
		default:
			out.Set(k, CloneElement(v))
		}
	}
	return out
}

// CloneElement is _.cloneElement: a deep copy in which instances become their JSON.
func CloneElement(v any) any {
	switch x := v.(type) {
	case *Obj:
		return x.ToJSON()
	case *List:
		return x.ToJSON()
	case *Description:
		return x.ToJSON()
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = CloneElement(e)
		}
		return out
	case *jsonv.Object:
		out := jsonv.NewObject()
		for _, k := range x.Keys() {
			out.Set(k, CloneElement(x.Value(k)))
		}
		return out
	}
	return v
}

// isObject is _.isObject.
func isObject(v any) bool {
	switch v.(type) {
	case *jsonv.Object, []any, *Obj, *List, *Description:
		return true
	}
	return false
}
