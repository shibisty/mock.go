package data

import (
	"encoding/json"
	"fmt"

	"mock/internal/jsonv"
)

// Record is a record of a collection: an object (or an array) with a primary key.
// Relational properties resolve to the current foreign records whenever they are read.
//
// A record is a snapshot: an update replaces it in the collection with a new record that
// has the same primary key. Values returned by Get must not be changed in place; use
// Collection.Update.
type Record struct {
	key   string
	value any // *Object or []any
	// arrayProps holds the non-index properties of an array record (relations).
	arrayProps *Object
	relations  *relationMap
}

// relationMap is kRelationMap: relations by serialized path, in definition order.
type relationMap struct {
	paths []string
	byKey map[string]*Relation
}

func newRelationMap() *relationMap { return &relationMap{byKey: map[string]*Relation{}} }

func (m *relationMap) get(path string) *Relation {
	if m == nil {
		return nil
	}
	return m.byKey[path]
}

func (m *relationMap) set(path string, r *Relation) {
	if _, ok := m.byKey[path]; !ok {
		m.paths = append(m.paths, path)
	}
	m.byKey[path] = r
}

func (m *relationMap) each(fn func(path string, r *Relation)) {
	if m == nil {
		return
	}
	for _, p := range append([]string(nil), m.paths...) {
		if r, ok := m.byKey[p]; ok {
			fn(p, r)
		}
	}
}

// PrimaryKey is the record's internal primary key (a UUID).
func (r *Record) PrimaryKey() string { return r.key }

// Get returns the value at a dot-separated path ("name", "address.city", "posts.0");
// nil when it is null or missing. Objects are *Object, arrays []any, numbers float64, and
// related records *Record.
func (r *Record) Get(path string) any {
	v, ok := r.Lookup(path)
	if !ok {
		return nil
	}
	return v
}

// Lookup returns the value at path and whether it is defined.
func (r *Record) Lookup(path string) (any, bool) {
	if r == nil {
		return nil, false
	}
	return getPath(r, ParsePath(path))
}

// LookupPath is Lookup with the path as property names and indices.
func (r *Record) LookupPath(path []any) (any, bool) { return getPath(r, path) }

// Value returns the record as plain data: objects, arrays and scalars, with relations
// resolved (a relation leading back to a record already being resolved is left out).
func (r *Record) Value() any { return plainValue(r) }

// MarshalJSON writes the record as JSON.
func (r *Record) MarshalJSON() ([]byte, error) {
	s, ok := jsonv.Stringify(jsonReady(r.Value()))
	if !ok {
		return nil, fmt.Errorf("data: record %s has no JSON form", r.key)
	}
	return []byte(s), nil
}

// Decode stores the record into v (a pointer), through JSON.
func (r *Record) Decode(v any) error {
	b, err := r.MarshalJSON()
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// String is the record's JSON.
func (r *Record) String() string { return stringify(r) }

// IsRecord reports whether v is a record (a value with a primary key).
func IsRecord(v any) bool { return isRecordValue(v) }
