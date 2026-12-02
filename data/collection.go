package data

import (
	"crypto/rand"
	"fmt"
	"strings"
	"sync/atomic"
)

var collectionsCreated atomic.Int64

// Collection is a collection of records described by a schema.
//
// Collections are not safe for concurrent use: guard them with a mutex when handlers run
// in parallel. Related collections share relations, so one mutex should guard all of them.
type Collection struct {
	id      uint64
	schema  Schema
	records []*Record
	// Hooks are the collection's life-cycle events.
	Hooks *Hooks
	// Foreign record updates made through relational properties are started without
	// waiting in JavaScript: their drafts are made at once, their hooks run while the
	// owner update waits for its schema (beforeValidate), and they are stored after the
	// owner record is (deferred).
	beforeValidate []func()
	deferred       []func()
}

// Extension extends collections (see Persist).
type Extension interface {
	Name() string
	Extend(c *Collection)
}

// NewCollection returns an empty collection of records validated by schema (nil accepts
// any object or array).
func NewCollection(schema Schema, extensions ...Extension) *Collection {
	if schema == nil {
		schema = AnySchema
	}
	c := &Collection{id: collectionID(collectionsCreated.Add(1)), schema: schema, Hooks: &Hooks{}}
	for _, e := range extensions {
		e.Extend(c)
	}
	return c
}

// ID is the collection's id: reproducible from the order collections are created in.
func (c *Collection) ID() uint64 { return c.id }

// collectionID is the cyrb53 hash of the creation counter.
func collectionID(n int64) uint64 {
	value := fmt.Sprint(n)
	h1, h2 := uint32(0xdeadbeef), uint32(0x41c6ce57)
	for _, ch := range []byte(value) {
		h1 = (h1 ^ uint32(ch)) * 2654435761
		h2 = (h2 ^ uint32(ch)) * 1597334677
	}
	h1 = (h1 ^ (h1 >> 16)) * 2246822507
	h1 ^= (h2 ^ (h2 >> 13)) * 3266489909
	h2 = (h2 ^ (h2 >> 16)) * 2246822507
	h2 ^= (h1 ^ (h1 >> 13)) * 3266489909
	return 4294967296*uint64(2097151&h2) + uint64(h1)
}

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Option configures a query.
type Option func(*options)

type options struct {
	strict  bool
	take    *int
	skip    *int
	cursor  *Record
	orderBy []sortCriterion
}

// Strict makes an operation fail when no record matches.
func Strict() Option { return func(o *options) { o.strict = true } }

// Take limits the number of matching records; a negative number takes from the end.
func Take(n int) Option { return func(o *options) { o.take = &n } }

// Skip skips a number of matching records.
func Skip(n int) Option { return func(o *options) { o.skip = &n } }

// Cursor starts the query at a record.
func Cursor(r *Record) Option { return func(o *options) { o.cursor = r } }

// OrderBy sorts by the value at a dot-separated path; several OrderBy options sort by
// each in turn.
func OrderBy(path string, direction SortDirection) Option {
	return func(o *options) {
		o.orderBy = append(o.orderBy, sortCriterion{path: ParsePath(path), dir: direction})
	}
}

func buildOptions(opts []Option) *options {
	o := &options{}
	for _, opt := range opts {
		opt(o)
	}
	return o
}

// Create validates initial values with the schema and adds a record. Initial values are
// Go values (maps, structs, slices, numbers, ...); related records are passed as *Record.
func (c *Collection) Create(initialValues any) (rec *Record, err error) {
	defer catch(&err)
	return c.create(normalize(initialValues)), nil
}

func (c *Collection) create(initialValues any) *Record {
	record := c.validateInitialValues(initialValues)
	restored := false
	primaryKey := randomUUID()
	if r, ok := initialValues.(*Record); ok {
		restored = true
		primaryKey = r.key
	}
	record.key = primaryKey
	record.relations = newRelationMap()
	if c.Hooks.create.count() > 0 {
		c.Hooks.create.emit(&CreateEvent{Record: record, InitialValues: initialValues, Restored: restored})
	}
	c.records = append(c.records, record)
	return record
}

// restore adds an existing record without emitting hooks (for extensions hydrating a
// collection).
func (c *Collection) restore(initialValues *Record) *Record {
	record := c.validateInitialValues(initialValues)
	record.key = initialValues.key
	record.relations = newRelationMap()
	c.records = append(c.records, record)
	return record
}

func (c *Collection) validateInitialValues(initialValues any) *Record {
	sanitized, restore := sanitizeInitialValues(initialValues)
	out, err := c.schema.Validate(sanitized)
	if err != nil {
		throw(&OperationError{
			Message: "Failed to create a new record with initial values: does not match the schema. Please see the schema validation errors above.",
			Code:    InvalidInitialValues,
			Cause:   err,
		})
	}
	out = normalize(out)
	switch out.(type) {
	case *Object, []any:
	default:
		throw(operationf(InvalidInitialValues, "Failed to create a record with initial values (%j): expected the record to be an object or an array", initialValues))
	}
	record := &Record{value: out}
	restore(record)
	return record
}

type restoreEntry struct {
	path   []any
	record *Record   // a nested record: the object at path becomes a record again
	getter *Relation // a relational getter at path
	symbol bool
}

// sanitizeInitialValues resolves relational getters into plain values and breaks
// self-referencing cycles; restore puts the internals back on the validated record.
func sanitizeInitialValues(initialValues any) (any, func(*Record)) {
	var entries []restoreEntry
	visited := map[string]bool{}
	var sanitize func(v any, path []any) any
	sanitize = func(v any, path []any) any {
		if items, ok := arrayItems(v); ok {
			out := newArray(len(items))
			for i, e := range items {
				out[i] = sanitize(e, appendPath(path, i))
			}
			return out
		}
		if !isPlainObject(v) {
			return v
		}
		rec, _ := v.(*Record)
		revisit := rec != nil && visited[rec.key]
		if rec != nil && !revisit {
			visited[rec.key] = true
		}
		o := &Object{}
		for _, k := range ownKeys(v) {
			child, _ := prop(v, k)
			childPath := appendPath(path, k)
			if rec != nil && revisit {
				if rel := rec.relations.get(k); rel != nil && !isNullish(child) {
					entries = append(entries, restoreEntry{path: childPath, getter: rel})
					o.Set(k, rel.defaultValue())
					continue
				}
			}
			o.Set(k, sanitize(child, childPath))
		}
		if rec != nil && len(path) > 0 {
			entries = append(entries, restoreEntry{path: path, record: rec, symbol: true})
		}
		return o
	}
	sanitized := sanitize(initialValues, nil)
	return sanitized, func(record *Record) {
		for _, e := range entries {
			if e.symbol {
				restoreRecordAt(record, e.path, e.record)
				continue
			}
			definePropertyAtPath(record, e.path, e.getter)
		}
	}
}

// restoreRecordAt gives the object at path the primary key and relations of rec.
func restoreRecordAt(root *Record, path []any, rec *Record) {
	var parent any = root
	for i, k := range path {
		next, _ := prop(parent, k)
		if !isObjectLike(next) {
			full := make([]any, 0, len(path)+1)
			full = append(full, path...)
			full = append(full, nil)
			panic(invariantf("Failed to define property at path \"%j\": part \"%s\" is not an object", full, keyString(path[i])))
		}
		if i == len(path)-1 {
			switch x := next.(type) {
			case *Object:
				defineOwn(parent, k, &Record{key: rec.key, value: x, relations: rec.relations})
			case *Record:
				x.key, x.relations = rec.key, rec.relations
			}
			return
		}
		parent = next
	}
}

// CreateMany creates count records with the values the factory returns.
func (c *Collection) CreateMany(count int, factory func(index int) any) ([]*Record, error) {
	out := make([]*Record, 0, count)
	var first error
	for i := 0; i < count; i++ {
		r, err := c.Create(factory(i))
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		out = append(out, r)
	}
	if first != nil {
		return nil, &OperationError{Message: `Failed to execute "createMany" on collection: unexpected error`, Code: UnexpectedError, Cause: first}
	}
	return out, nil
}

// FindFirst returns the first record matching the query (nil query: the first record);
// nil when none matches.
func (c *Collection) FindFirst(q *Query, opts ...Option) (rec *Record, err error) {
	defer catch(&err)
	return c.findFirst(q, buildOptions(opts)), nil
}

func (c *Collection) findFirst(q *Query, o *options) *Record {
	if q == nil {
		var first *Record
		if len(c.records) > 0 {
			first = c.records[0]
		}
		if o != nil && o.strict && first == nil {
			throw(operationf(StrictQueryWithoutResults, `Failed to execute "findFirst" on collection without a query: the collection is empty`))
		}
		return first
	}
	var result *Record
	c.query(q, &options{}, func(r *Record) bool {
		result = r
		return false
	})
	if o != nil && o.strict && result == nil {
		throw(operationf(StrictQueryWithoutResults, `Failed to execute "findFirst" on collection: no record found matching the query`))
	}
	return result
}

// FindMany returns the records matching the query (nil query: all records).
func (c *Collection) FindMany(q *Query, opts ...Option) (recs []*Record, err error) {
	defer catch(&err)
	return c.findMany(q, buildOptions(opts)), nil
}

func (c *Collection) findMany(q *Query, o *options) []*Record {
	if q == nil {
		q = NewQuery(func(any) bool { return true })
	}
	results := []*Record{}
	c.query(q, o, func(r *Record) bool {
		results = append(results, r)
		return true
	})
	if o.strict && len(results) == 0 {
		throw(operationf(StrictQueryWithoutResults, `Failed to execute "findMany" on collection: no records found matching the query`))
	}
	if len(o.orderBy) > 0 {
		sortResults(o.orderBy, results)
	}
	return results
}

func (c *Collection) where(pred func(*Record) bool) *Query {
	return NewQuery(nil).Where(func(v any) bool {
		r, ok := v.(*Record)
		return ok && pred(r)
	})
}

// UpdateFunc changes a draft of a record.
type UpdateFunc func(draft *Draft)

// Update changes the first record matching target (a *Query, or a *Record to update that
// record) and returns the updated record; nil when none matches.
func (c *Collection) Update(target any, data UpdateFunc, opts ...Option) (rec *Record, err error) {
	defer catch(&err)
	o := buildOptions(opts)
	var q *Query
	switch x := target.(type) {
	case *Record:
		q = NewQuery(func(v any) bool {
			r, ok := v.(*Record)
			return ok && r.key == x.key
		})
	case *Query:
		q = x
	default:
		return nil, &TypeError{Message: fmt.Sprintf("Invalid update target %T", target)}
	}
	prev := c.findFirst(q, nil)
	if prev == nil {
		if o.strict {
			throw(operationf(StrictQueryWithoutResults, `Failed to execute "update" on collection: no record found matching the query`))
		}
		return nil, nil
	}
	defer c.runDeferred()
	next := c.produceRecord(prev, data)
	c.replaceRecord(prev, next)
	return next, nil
}

func (c *Collection) runDeferred() {
	c.runQueue(&c.beforeValidate)
	c.runQueue(&c.deferred)
}

func (c *Collection) runQueue(q *[]func()) {
	for len(*q) > 0 {
		fn := (*q)[0]
		*q = (*q)[1:]
		fn()
	}
}

// startUpdateMany is updateMany called without waiting for it (by a relation): see
// beforeValidate and deferred. Its failures are not reported, as in JavaScript.
func (c *Collection) startUpdateMany(owner *Collection, q *Query, data UpdateFunc) {
	var prevs []*Record
	var first *pendingUpdate
	var firstNext *Record
	failed := false
	attempt := func(fn func()) {
		if failed {
			return
		}
		var err error
		func() {
			defer catch(&err)
			fn()
		}()
		if err != nil {
			failed = true
		}
	}
	attempt(func() {
		prevs = c.findMany(q, &options{})
		if len(prevs) > 0 {
			first = c.prepareUpdate(prevs[0], data)
		}
	})
	if failed || first == nil {
		return
	}
	finish := func() {
		if firstNext == nil {
			attempt(func() { firstNext = c.finishUpdate(first) })
		}
	}
	owner.beforeValidate = append(owner.beforeValidate, finish)
	owner.deferred = append(owner.deferred, func() {
		defer c.runDeferred()
		finish()
		attempt(func() {
			c.replaceRecord(prevs[0], firstNext)
			for _, prev := range prevs[1:] {
				c.replaceRecord(prev, c.produceRecord(prev, data))
			}
		})
	})
}

// UpdateMany changes every record matching the query and returns the updated records.
func (c *Collection) UpdateMany(q *Query, data UpdateFunc, opts ...Option) (recs []*Record, err error) {
	defer catch(&err)
	return c.updateMany(q, data, buildOptions(opts)), nil
}

func (c *Collection) updateMany(q *Query, data UpdateFunc, o *options) []*Record {
	lookup := *o
	lookup.strict = false
	prevRecords := c.findMany(q, &lookup)
	if len(prevRecords) == 0 {
		if o.strict {
			throw(operationf(StrictQueryWithoutResults, `Failed to execute "updateMany" on collection: no records found matching the query`))
		}
		return []*Record{}
	}
	defer c.runDeferred()
	next := make([]*Record, 0, len(prevRecords))
	for _, prev := range prevRecords {
		// The foreign updates the previous record started are stored once this record's
		// draft is made.
		p := c.prepareUpdate(prev, data)
		c.runDeferred()
		r := c.finishUpdate(p)
		c.replaceRecord(prev, r)
		next = append(next, r)
	}
	if len(o.orderBy) > 0 {
		sortResults(o.orderBy, next)
	}
	return next
}

// Delete deletes the first record matching target (a *Query or a *Record) and returns it.
func (c *Collection) Delete(target any, opts ...Option) (rec *Record, err error) {
	defer catch(&err)
	o := buildOptions(opts)
	switch x := target.(type) {
	case *Record:
		c.deleteRecord(x)
		return x, nil
	case *Query:
		r := c.findFirst(x, nil)
		if r == nil {
			if o.strict {
				throw(operationf(StrictQueryWithoutResults, `Failed to execute "delete" on collection: no record found matching the query`))
			}
			return nil, nil
		}
		c.deleteRecord(r)
		return r, nil
	}
	return nil, &TypeError{Message: fmt.Sprintf("Invalid delete target %T", target)}
}

// DeleteMany deletes the records matching the query and returns them.
func (c *Collection) DeleteMany(q *Query, opts ...Option) (recs []*Record, err error) {
	defer catch(&err)
	return c.deleteMany(q, buildOptions(opts)), nil
}

func (c *Collection) deleteMany(q *Query, o *options) []*Record {
	lookup := *o
	lookup.strict = false
	records := c.findMany(q, &lookup)
	for i := len(records) - 1; i >= 0; i-- {
		c.deleteRecord(records[i])
	}
	if len(records) == 0 {
		if o.strict {
			throw(operationf(StrictQueryWithoutResults, `Failed to execute "deleteMany" on collection: no records found matching the query`))
		}
		return []*Record{}
	}
	return records
}

// Count is the number of records.
func (c *Collection) Count() int { return len(c.records) }

// All returns the records (the collection's own list: do not change it).
func (c *Collection) All() []*Record { return c.records }

// Clear deletes every record.
func (c *Collection) Clear() (err error) {
	defer catch(&err)
	for _, r := range append([]*Record(nil), c.records...) {
		c.deleteRecord(r)
	}
	c.records = c.records[:0]
	return nil
}

func (c *Collection) query(q *Query, o *options, yield func(*Record) bool) {
	records := c.records
	if len(o.orderBy) > 0 {
		records = append([]*Record(nil), c.records...)
		sortResults(o.orderBy, records)
	}
	if o.skip != nil && *o.skip < 0 {
		throw(invariantf(`Failed to query the collection: expected the "skip" pagination option to be a number larger or equal to 0 but got %j`, *o.skip))
	}
	shouldTake := -1
	delta := 1
	if o.take != nil {
		shouldTake = *o.take
		if shouldTake < 0 {
			shouldTake, delta = -shouldTake, -1
		}
	}
	start, end := 0, len(records)
	if delta == -1 {
		start, end = len(records)-1, -1
	}
	if o.cursor != nil {
		idx := -1
		for i, r := range records {
			if r.key == o.cursor.key {
				idx = i
				break
			}
		}
		if idx == -1 {
			return
		}
		start = idx
	}
	taken, skipped := 0, 0
	for i := start; i != end && (shouldTake < 0 || taken < shouldTake); i += delta {
		if i < 0 || i >= len(records) {
			break
		}
		r := records[i]
		if r != nil && q.Test(r) {
			if o.skip != nil && skipped < *o.skip {
				skipped++
				continue
			}
			if !yield(r) {
				return
			}
			taken++
		}
	}
}

func (c *Collection) indexOf(r *Record) int {
	for i, x := range c.records {
		if x.key == r.key {
			return i
		}
	}
	return -1
}

func (c *Collection) replaceRecord(prev, next *Record) {
	i := c.indexOf(prev)
	if i == -1 {
		throw(invariantf(`Failed to replace record "%j" with "%j": previous record not found`, prev, next))
	}
	c.records[i] = next
}

func (c *Collection) deleteRecord(r *Record) {
	if c.indexOf(r) == -1 {
		return
	}
	e := &DeleteEvent{DeletedRecord: r}
	c.Hooks.delete.emit(e)
	if !e.DefaultPrevented() {
		if i := c.indexOf(r); i != -1 {
			c.records = append(c.records[:i:i], c.records[i+1:]...)
		}
	}
}

// produceRecord applies an update function to a record: the changes go through the
// update hooks (which may revert them) and the schema is applied again.
func (c *Collection) produceRecord(prev *Record, update UpdateFunc) *Record {
	return c.finishUpdate(c.prepareUpdate(prev, update))
}

// pendingUpdate is an update whose draft is done: what happens synchronously in
// JavaScript before the first await of produceRecord.
type pendingUpdate struct {
	prev, frozenPrev, maybeNext *Record
	patches, inverse            []Patch
}

func (c *Collection) prepareUpdate(prev *Record, update UpdateFunc) *pendingUpdate {
	frozenPrev := cloneRecord(prev)

	draftInput := cloneRecord(prev)
	prev.relations.each(func(path string, _ *Relation) {
		p := stringPath(strings.Split(path, "."))
		v, _ := getPath(prev, p)
		if _, isArr := draftInput.value.([]any); isArr && len(p) == 1 {
			return
		}
		definePropertyAtPath(draftInput, p, v)
	})

	state, patches, inverse := produce(draftInput.value, update)
	maybeNext := &Record{key: prev.key, relations: prev.relations, value: state}
	return &pendingUpdate{prev: prev, frozenPrev: frozenPrev, maybeNext: maybeNext, patches: patches, inverse: inverse}
}

// finishUpdate routes the changes through the update hooks and applies the schema again.
func (c *Collection) finishUpdate(p *pendingUpdate) *Record {
	prev, frozenPrev, maybeNext, patches, inverse := p.prev, p.frozenPrev, p.maybeNext, p.patches, p.inverse

	var relationPaths [][]string
	prev.relations.each(func(path string, _ *Relation) {
		relationPaths = append(relationPaths, strings.Split(path, "."))
	})
	var updatedRelations [][]string
	seen := map[string]bool{}
	var passthrough []int
	for i, p := range patches {
		var match []string
		for _, rp := range relationPaths {
			if relationPathMatches(rp, p.Path) {
				match = rp
				break
			}
		}
		if match != nil {
			key := strings.Join(match, ".")
			if !seen[key] {
				seen[key] = true
				updatedRelations = append(updatedRelations, match)
			}
			continue
		}
		passthrough = append(passthrough, i)
	}

	var undo []Patch
	for _, i := range passthrough {
		p := patches[i]
		prevValue, _ := getPath(prev, p.Path)
		e := &UpdateEvent{PrevRecord: frozenPrev, NextRecord: maybeNext, Path: p.Path, PrevValue: prevValue, NextValue: p.Value}
		c.Hooks.update.emit(e)
		if e.DefaultPrevented() {
			undo = append(undo, inverse[i])
		}
	}
	for _, rp := range updatedRelations {
		path := stringPath(rp)
		prevValue, _ := getPath(prev, path)
		nextValue, _ := getPath(maybeNext, path)
		c.Hooks.update.emit(&UpdateEvent{PrevRecord: frozenPrev, NextRecord: maybeNext, Path: path, PrevValue: prevValue, NextValue: nextValue})
	}

	var nextRecord any = maybeNext
	if len(undo) > 0 {
		nextRecord = applyPatches(maybeNext.value, undo)
	}
	sanitized, _ := sanitizeInitialValues(nextRecord)
	// The schema is awaited: foreign updates started by the hooks go on meanwhile.
	c.runQueue(&c.beforeValidate)
	out, err := c.schema.Validate(sanitized)
	if err != nil {
		throw(invariantf("Failed to update record (%j): resulting record does not match the schema", frozenPrev))
	}
	final := &Record{key: prev.key, relations: prev.relations, value: normalize(out)}
	// Top-level relational getters move to the new record.
	switch root := prev.value.(type) {
	case *Object:
		for _, k := range root.Keys() {
			if rel, ok := root.Value(k).(*Relation); ok {
				defineOwn(final, k, rel)
			}
		}
	case []any:
		for _, k := range prev.arrayProps.Keys() {
			if rel, ok := prev.arrayProps.Value(k).(*Relation); ok {
				defineOwn(final, k, rel)
			}
		}
	}
	return final
}

func relationPathMatches(relationPath []string, path []any) bool {
	if len(path) < len(relationPath) {
		return false
	}
	for i, k := range relationPath {
		s, ok := path[i].(string)
		if !ok || s != k {
			return false
		}
	}
	if len(path) == len(relationPath) {
		return true
	}
	if len(path) != len(relationPath)+1 {
		return false
	}
	next := path[len(relationPath)]
	if _, ok := next.(int); ok {
		return true
	}
	return next == "length"
}
