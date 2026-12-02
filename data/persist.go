package data

// Persistence: a port of @msw/data's persist extension. The browser version saves the
// collections to localStorage when the page is hidden and hydrates them when they are
// created; here they are saved by Persister.Flush into a Storage (memory or files).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"mock/internal/jsonv"
)

const (
	storageKey     = "msw/data/storage"
	storageVersion = 2
	metadataKey    = "__metadata__"
)

// Storage keeps strings by key, like localStorage.
type Storage interface {
	GetItem(key string) (string, bool)
	SetItem(key, value string) error
}

// MemoryStorage is a Storage in memory.
type MemoryStorage struct {
	mu    sync.Mutex
	items map[string]string
}

// NewMemoryStorage returns an empty MemoryStorage.
func NewMemoryStorage() *MemoryStorage { return &MemoryStorage{items: map[string]string{}} }

// GetItem returns the value of key.
func (s *MemoryStorage) GetItem(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[key]
	return v, ok
}

// SetItem stores the value of key.
func (s *MemoryStorage) SetItem(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[key] = value
	return nil
}

// DirStorage is a Storage that keeps every key in a file of a directory.
type DirStorage struct{ Dir string }

func (s DirStorage) file(key string) string {
	return filepath.Join(s.Dir, strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(key)+".json")
}

// GetItem reads the file of key.
func (s DirStorage) GetItem(key string) (string, bool) {
	b, err := os.ReadFile(s.file(key))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// SetItem writes the file of key.
func (s DirStorage) SetItem(key, value string) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp := s.file(key) + ".tmp"
	if err := os.WriteFile(tmp, []byte(value), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.file(key))
}

// Persister persists the collections it extends (see Persist).
type Persister struct {
	storage     Storage
	collections []*Collection
	errs        []error
}

// Persist returns an extension that hydrates a collection from storage when the
// collection is created, and saves it when Flush is called. Collections are told apart
// by their ID: the order they are created in.
//
//	store := data.DirStorage{Dir: "state"}
//	p := data.Persist(store)
//	users := data.NewCollection(userSchema, p)
//	...
//	p.Flush()
func Persist(storage Storage) *Persister { return &Persister{storage: storage} }

// Name is "persist".
func (p *Persister) Name() string { return "persist" }

// Err reports the hydration failures.
func (p *Persister) Err() error { return errors.Join(p.errs...) }

func collectionKey(c *Collection) string { return fmt.Sprintf("%s/%d", storageKey, c.id) }

// Extend hydrates the collection.
func (p *Persister) Extend(c *Collection) {
	p.collections = append(p.collections, c)
	raw, ok := p.storage.GetItem(collectionKey(c))
	if !ok || raw == "" {
		return
	}
	var err error
	func() {
		defer catch(&err)
		parsed, perr := jsonv.Parse(raw)
		if perr != nil {
			throw(perr)
		}
		data, _ := parsed.(*Object)
		if data == nil {
			throw(errors.New("persisted data is not an object"))
		}
		if v, _ := data.Value("version").(float64); v != storageVersion {
			// An incompatible version is skipped.
			return
		}
		if id, _ := data.Value("collectionId").(float64); uint64(id) != c.id {
			throw(invariantf(`Failed to hydrate data for collection "%s": parsed a state of an unknown collection "%s"`, fmt.Sprint(c.id), jsString(data.Value("collectionId"))))
		}
		records, _ := data.Value("records").([]any)
		for _, r := range records {
			c.restore(deserializeRecord(r))
		}
	}()
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("data: hydrating collection %d: %w", c.id, err))
	}
}

// Flush saves every collection the persister extends.
func (p *Persister) Flush() error {
	var errs []error
	for _, c := range p.collections {
		if err := p.save(c); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (p *Persister) save(c *Collection) (err error) {
	defer catch(&err)
	records := make([]any, 0, len(c.records))
	for _, r := range c.records {
		records = append(records, serializeRecord(r))
	}
	doc := jsonv.FromPairs(
		jsonv.Pair{Key: "version", Value: float64(storageVersion)},
		jsonv.Pair{Key: "collectionId", Value: float64(c.id)},
		jsonv.Pair{Key: "records", Value: records},
	)
	s, _ := jsonv.Stringify(jsonReady(doc))
	return p.storage.SetItem(collectionKey(c), s)
}

// serializeRecord turns a record into a plain value its schema accepts; the primary keys
// of the record and of the records in it go into "__metadata__".
func serializeRecord(r *Record) any {
	visited := map[string]bool{}
	var serialize func(v any) any
	serialize = func(v any) any {
		if items, ok := arrayItems(v); ok {
			out := newArray(len(items))
			for i, e := range items {
				out[i] = serialize(e)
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
			if rec != nil && revisit {
				if rel := rec.relations.get(k); rel != nil && !isNullish(child) {
					o.Set(k, rel.defaultValue())
					continue
				}
			}
			o.Set(k, serialize(child))
		}
		if rec != nil {
			o.Set(metadataKey, jsonv.FromPairs(jsonv.Pair{Key: "primaryKey", Value: rec.key}))
		}
		return o
	}
	out := serialize(r)
	if o, ok := out.(*Object); !ok || !o.Has(metadataKey) {
		throw(invariantf(`Failed to serialize record "%s": serialized value is not a record`, r.key))
	}
	return out
}

// deserializeRecord turns "__metadata__" back into records.
func deserializeRecord(v any) *Record {
	out := restoreInternals(v)
	r, ok := out.(*Record)
	if !ok {
		throw(invariantf("Failed to deserialize record: primary key is missing"))
	}
	return r
}

func restoreInternals(v any) any {
	switch x := v.(type) {
	case []any:
		for i, e := range x {
			x[i] = restoreInternals(e)
		}
		return x
	case *Object:
		for _, k := range x.Keys() {
			x.Set(k, restoreInternals(x.Value(k)))
		}
		meta, ok := x.Value(metadataKey).(*Object)
		if !ok {
			return x
		}
		pk, _ := meta.Value("primaryKey").(string)
		x.Delete(metadataKey)
		return &Record{key: pk, value: x, relations: newRelationMap()}
	}
	return v
}
