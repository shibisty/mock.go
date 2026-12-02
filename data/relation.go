package data

import (
	"fmt"
	"strings"
)

// RelationOptions configure a relation.
type RelationOptions struct {
	// Role tells apart several relations to the same collection.
	Role string
	// Unique forbids referencing a foreign record another owner already references.
	Unique bool
	// OnDelete "cascade" deletes the owners of a deleted foreign record; by default the
	// reference is just removed.
	OnDelete string
}

// RelationOption sets a relation option.
type RelationOption func(*RelationOptions)

// Role sets the relation role.
func Role(role string) RelationOption { return func(o *RelationOptions) { o.Role = role } }

// Unique makes the relation unique.
func Unique() RelationOption { return func(o *RelationOptions) { o.Unique = true } }

// OnDeleteCascade deletes owner records when their foreign record is deleted.
func OnDeleteCascade() RelationOption { return func(o *RelationOptions) { o.OnDelete = "cascade" } }

// RelationDef declares a relation for Collection.DefineRelations.
type RelationDef struct {
	path    []string
	many    bool
	foreign []*Collection
	options RelationOptions
}

// One declares a relation to one record of foreign (a *Collection, or []*Collection for
// a polymorphic relation) at a dot-separated path.
func One(path string, foreign any, opts ...RelationOption) RelationDef {
	return newRelationDef(path, false, foreign, opts)
}

// Many declares a relation to many records of foreign at path.
func Many(path string, foreign any, opts ...RelationOption) RelationDef {
	return newRelationDef(path, true, foreign, opts)
}

func newRelationDef(path string, many bool, foreign any, opts []RelationOption) RelationDef {
	d := RelationDef{path: strings.Split(path, "."), many: many}
	switch x := foreign.(type) {
	case *Collection:
		d.foreign = []*Collection{x}
	case []*Collection:
		d.foreign = x
	}
	for _, opt := range opts {
		opt(&d.options)
	}
	return d
}

// DefineRelations defines relations for the records of this collection: the existing ones
// and those created from now on.
func (c *Collection) DefineRelations(defs ...RelationDef) (err error) {
	defer catch(&err)
	initialize := func(record *Record, initialValues any) {
		for _, d := range defs {
			rel := &Relation{owner: c, foreign: d.foreign, options: d.options, many: d.many, foreignKeys: &keySet{}}
			rel.initialize(record, d.path, initialValues)
		}
	}
	for _, r := range append([]*Record(nil), c.records...) {
		initialize(r, r)
	}
	c.Hooks.EarlyOnCreate(func(e *CreateEvent) {
		initialize(e.Record, e.InitialValues)
	})
	return nil
}

// keySet is an insertion-ordered set of primary keys.
type keySet struct {
	keys []string
	set  map[string]bool
}

func (s *keySet) add(k string) {
	if s.set == nil {
		s.set = map[string]bool{}
	}
	if !s.set[k] {
		s.set[k] = true
		s.keys = append(s.keys, k)
	}
}

func (s *keySet) has(k string) bool { return s.set[k] }

func (s *keySet) delete(k string) {
	if !s.set[k] {
		return
	}
	delete(s.set, k)
	for i, x := range s.keys {
		if x == k {
			s.keys = append(s.keys[:i:i], s.keys[i+1:]...)
			return
		}
	}
}

func (s *keySet) clear() { s.keys, s.set = nil, nil }

func (s *keySet) size() int { return len(s.keys) }

// Relation is the relation of one owner record at one path.
type Relation struct {
	owner       *Collection
	foreign     []*Collection
	options     RelationOptions
	many        bool
	foreignKeys *keySet
	path        []string
	// nullable is set when the initial value of the relational property is null.
	nullable bool
}

// ForeignKeys are the primary keys of the referenced records.
func (r *Relation) ForeignKeys() []string { return append([]string(nil), r.foreignKeys.keys...) }

func (r *Relation) getPath() []string {
	if r.path == nil {
		throw(invariantf("Failed to retrieve path for relation: relation is not initialized"))
	}
	return r.path
}

func (r *Relation) serializedPath() string { return strings.Join(r.getPath(), ".") }

func (r *Relation) errorDetails() RelationErrorDetails {
	return RelationErrorDetails{Path: r.path, OwnerCollection: r.owner, ForeignCollections: r.foreign, Options: r.options}
}

func (r *Relation) fail(code RelationErrorCode, format string, args ...any) {
	throw(&RelationError{Message: formatMessage(format, args...), Code: code, Details: r.errorDetails()})
}

// get is the relational getter.
func (r *Relation) get() any {
	v := r.resolve()
	if !isUndefined(v) {
		return v
	}
	if r.nullable {
		return nil
	}
	return r.defaultValue()
}

// set is the relational setter.
func (r *Relation) set() {
	r.fail(UnexpectedSetExpression, "Failed to set property \"%s\" on collection (%s): relational properties are read-only and can only be updated via collection updates",
		r.serializedPath(), fmt.Sprint(r.owner.id))
}

func (r *Relation) defaultValue() any {
	if r.many {
		return newArray(0)
	}
	return undefined
}

func (r *Relation) resolve() any {
	if r.foreignKeys.size() == 0 {
		return undefined
	}
	if !r.many {
		first := r.foreignKeys.keys[0]
		for _, fc := range r.foreign {
			if rec := fc.findFirst(fc.where(func(x *Record) bool { return x.key == first }), nil); rec != nil {
				return rec
			}
		}
		return undefined
	}
	out := newArray(0)
	for _, fc := range r.foreign {
		for _, rec := range fc.findMany(fc.where(func(x *Record) bool { return r.foreignKeys.has(x.key) }), &options{}) {
			out = append(out, rec)
		}
	}
	return out
}

func (r *Relation) referencesOwner() bool {
	for _, fc := range r.foreign {
		if fc == r.owner {
			return true
		}
	}
	return false
}

// relationsToOwner lists the relations of a foreign record back to the owner collection
// with the same role.
func (r *Relation) relationsToOwner(foreignRecord any) []*Relation {
	rec, ok := foreignRecord.(*Record)
	if !ok {
		panic(&TypeError{Message: "foreignRecord[kRelationMap] is not iterable"})
	}
	selfReferencing := r.referencesOwner()
	own := r.serializedPath()
	var out []*Relation
	rec.relations.each(func(path string, rel *Relation) {
		if selfReferencing && path == own {
			return
		}
		for _, fc := range rel.foreign {
			if fc == r.owner && rel.options.Role == r.options.Role {
				out = append(out, rel)
				return
			}
		}
	})
	return out
}

func (r *Relation) otherOwnerFor(foreignRecords []*Record) *Record {
	path := r.serializedPath()
	return r.owner.findFirst(r.owner.where(func(other *Record) bool {
		rel := other.relations.get(path)
		if rel == nil {
			return false
		}
		for _, f := range foreignRecords {
			if rel.foreignKeys.has(f.key) {
				return true
			}
		}
		return false
	}), nil)
}

func (r *Relation) foreignRecordsByKeys(keys func(string) bool) []*Record {
	var out []*Record
	for _, fc := range r.foreign {
		out = append(out, fc.findMany(fc.where(func(x *Record) bool { return keys(x.key) }), &options{})...)
	}
	return out
}

// initialize sets the relation up on an owner record.
func (r *Relation) initialize(record *Record, path []string, initialValues any) {
	r.path = path
	serialized := strings.Join(path, ".")
	r.initializeRelation(path, record, initialValues)

	signal := &abortSignal{}
	opt := withSignal(signal)

	r.owner.Hooks.OnDelete(func(e *DeleteEvent) {
		if e.DeletedRecord.relations.get(serialized) == r {
			signal.abort()
		}
	}, opt)

	for _, fc := range r.foreign {
		fc.Hooks.OnCreate(func(e *CreateEvent) {
			foreignRecord := e.Record
			for _, foreignRelation := range r.relationsToOwner(foreignRecord) {
				fr := foreignRelation
				owners := r.owner.findMany(r.owner.where(func(x *Record) bool { return fr.foreignKeys.has(x.key) }), &options{})
				for _, owner := range owners {
					if rel := owner.relations.get(serialized); rel != nil {
						rel.foreignKeys.add(foreignRecord.key)
					}
				}
			}
		}, opt)

		fc.Hooks.OnDelete(func(e *DeleteEvent) {
			deleted := e.DeletedRecord
			r.foreignKeys.delete(deleted.key)
			if r.options.OnDelete == "cascade" {
				foreignRelations := r.relationsToOwner(deleted)
				r.owner.deleteMany(r.owner.where(func(x *Record) bool {
					for _, fr := range foreignRelations {
						if fr.foreignKeys.has(x.key) {
							return true
						}
					}
					return false
				}), &options{})
			}
		}, opt)
	}

	// Updates of foreign records through the owner (users.update(q, set "country.code"))
	// are foreign record updates, not owner updates.
	r.owner.Hooks.EarlyOnUpdate(func(e *UpdateEvent) {
		if len(e.Path) <= len(path) || !pathHasPrefix(e.Path, path) || isRecordValue(e.NextValue) {
			return
		}
		if e.PrevRecord.relations.get(serialized) != r {
			return
		}
		var targetKey string
		hasTarget := false
		var foreignPath []any
		if r.many {
			idx, ok := e.Path[len(path)].(int)
			if !ok {
				return
			}
			resolved, isArr := r.resolve().([]any)
			if !isArr || idx >= len(resolved) {
				return
			}
			target, isRec := resolved[idx].(*Record)
			if !isRec {
				return
			}
			targetKey, hasTarget = target.key, true
			foreignPath = e.Path[len(path)+1:]
		} else {
			foreignPath = e.Path[len(path):]
		}
		if len(foreignPath) == 0 {
			return
		}
		e.PreventDefault()
		e.StopImmediatePropagation()
		nextValue := e.NextValue
		for _, fc := range r.foreign {
			fc.startUpdateMany(r.owner, fc.where(func(x *Record) bool {
				if hasTarget {
					return x.key == targetKey
				}
				return r.foreignKeys.has(x.key)
			}), func(d *Draft) { d.setCreating(foreignPath, nextValue) })
		}
	}, opt)

	// Owner updates that point the relational property at other foreign records.
	r.owner.Hooks.OnUpdate(func(e *UpdateEvent) {
		if !pathEquals(e.Path, path) {
			return
		}
		if e.PrevRecord.relations.get(serialized) != r {
			return
		}
		ownerKey := e.PrevRecord.key
		joined := pathString(e.Path)
		if next, ok := e.NextValue.(*Record); ok && !r.many {
			e.PreventDefault()
			old := r.foreignRecordsByKeys(r.foreignKeys.has)
			var disassociate []*Relation
			for _, rec := range old {
				disassociate = append(disassociate, r.relationsToOwner(rec)...)
			}
			if r.options.Unique && len(disassociate) > 0 {
				r.fail(ForbiddenUniqueUpdate, `Failed to update a unique relation at "%s": the foreign record is already associated with another owner`, joined)
			}
			for _, fr := range disassociate {
				fr.foreignKeys.delete(ownerKey)
			}
			if r.options.Unique && r.otherOwnerFor([]*Record{next}) != nil {
				r.fail(ForbiddenUniqueUpdate, `Failed to update a unique relation at "%s": the foreign record is already associated with another owner`, joined)
			}
			r.foreignKeys.clear()
			r.foreignKeys.add(next.key)
			for _, fr := range r.relationsToOwner(next) {
				fr.foreignKeys.add(ownerKey)
			}
			return
		}
		items, isArr := e.NextValue.([]any)
		if !r.many || !isArr {
			return
		}
		e.PreventDefault()
		var nextRecords []*Record
		nextKeys := &keySet{}
		for _, item := range items {
			rec, ok := item.(*Record)
			if !ok {
				r.fail(InvalidForeignRecord, `Failed to update a relation at "%s": expected relational value to be a record with a primary key, got "%j"`, joined, item)
			}
			nextRecords = append(nextRecords, rec)
			nextKeys.add(rec.key)
		}
		if r.options.Unique {
			var added []*Record
			for _, rec := range nextRecords {
				if !r.foreignKeys.has(rec.key) {
					added = append(added, rec)
				}
			}
			if len(added) > 0 && r.otherOwnerFor(added) != nil {
				r.fail(ForbiddenUniqueUpdate, `Failed to update a unique relation at "%s": the foreign record is already associated with another owner`, joined)
			}
		}
		for _, removed := range r.foreignRecordsByKeys(r.foreignKeys.has) {
			if nextKeys.has(removed.key) {
				continue
			}
			for _, fr := range r.relationsToOwner(removed) {
				fr.foreignKeys.delete(ownerKey)
			}
		}
		r.foreignKeys.clear()
		for _, k := range nextKeys.keys {
			r.foreignKeys.add(k)
		}
		for _, rec := range nextRecords {
			for _, fr := range r.relationsToOwner(rec) {
				fr.foreignKeys.add(ownerKey)
			}
		}
	}, opt)
}

func pathHasPrefix(p []any, prefix []string) bool {
	for i, k := range prefix {
		s, ok := p[i].(string)
		if !ok || s != k {
			return false
		}
	}
	return true
}

func pathEquals(p []any, other []string) bool {
	return len(p) == len(other) && pathHasPrefix(p, other)
}

func (r *Relation) initializeRelation(path []string, record *Record, initialValues any) {
	serialized := strings.Join(path, ".")
	p := stringPath(path)
	record.relations.set(serialized, r)

	initialValue, _ := getPath(record, p)
	if !isNullish(initialValue) {
		raw, _ := getPath(initialValues, p)
		var initialForeign []any
		if items, ok := raw.([]any); ok {
			initialForeign = items
		} else {
			initialForeign = []any{raw}
		}
		var foreign []any
		for _, f := range initialForeign {
			if truthy(f) {
				foreign = append(foreign, f)
			}
		}
		if r.options.Unique {
			unique := true
			for _, f := range foreign {
				for _, rel := range r.relationsToOwner(f) {
					if rel.foreignKeys.size() != 0 {
						unique = false
					}
				}
			}
			if !unique {
				r.fail(ForbiddenUniqueCreate, `Failed to create a unique relation at "%s": the foreign record is already associated with another owner`, serialized)
			}
			var recs []*Record
			for _, f := range foreign {
				if rec, ok := f.(*Record); ok {
					recs = append(recs, rec)
				}
			}
			if r.otherOwnerFor(recs) != nil {
				r.fail(ForbiddenUniqueCreate, `Failed to create a unique relation at "%s": the foreign record is already associated with another owner`, serialized)
			}
		}
		for _, f := range foreign {
			rec, ok := f.(*Record)
			if !ok {
				r.fail(InvalidForeignRecord, `Failed to store foreign record reference for "%s" relation: the referenced record (%j) is missing the primary key`, serialized, f)
			}
			r.foreignKeys.add(rec.key)
		}
		unsetPath(record, p)
	}
	r.nullable = initialValue == nil
	definePropertyAtPath(record, p, r)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil, Undefined:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && x == x
	case string:
		return x != ""
	}
	return true
}
