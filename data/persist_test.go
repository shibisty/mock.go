package data

// Ports of tests/extensions/persist.browser.test.ts: a page reload is a new set of
// collections created in the same order (collection ids restart).

import (
	"strings"
	"testing"
	"time"
)

func reload() { collectionsCreated.Store(0) }

func TestPersist(t *testing.T) {
	t.Run("persists records across page reloads", func(t *testing.T) {
		store := NewMemoryStorage()
		page := func() (*Collection, *Persister) {
			reload()
			p := Persist(store)
			return NewCollection(nameSchema(), p), p
		}
		users, p := page()
		create(t, users, M{"id": 1, "name": "John"})
		ok(t, p.Flush())
		users, p = page()
		ok(t, p.Err())
		expectEqual(t, users.All(), A{M{"id": 1, "name": "John"}}, "Persist the record across page reloads")
		create(t, users, M{"id": 2, "name": "Kate"})
		ok(t, p.Flush())
		users, _ = page()
		expectEqual(t, users.All(), A{M{"id": 1, "name": "John"}, M{"id": 2, "name": "Kate"}}, "Accumulates records")
	})

	blog := func(store Storage) (*Collection, *Collection, *Persister) {
		reload()
		var userSchema, postSchema *zschema
		userSchema = zObject(zf("id", zNumber()), zf("posts", zLazy(func() *zschema { return zArray(postSchema).optional().withDefault(A{}) })))
		postSchema = zObject(zf("title", zString()), zf("author", zLazy(func() *zschema { return userSchema.optional() })))
		p := Persist(store)
		users := NewCollection(userSchema, p)
		posts := NewCollection(postSchema, p)
		ok(t, users.DefineRelations(Many("posts", posts)))
		ok(t, posts.DefineRelations(One("author", users)))
		return users, posts, p
	}
	checkBlog := func(t *testing.T, users, posts *Collection) {
		t.Helper()
		user := first(t, users, byID(1))
		items, _ := user.Get("posts").([]any)
		if len(items) != 2 || field(items[0], "title") != "First" || field(items[1], "title") != "Second" {
			t.Fatalf("user.posts %s", show(plainOf(user.Get("posts"))))
		}
		for _, it := range items {
			expectID(t, field(it, "author"), 1)
		}
		author := first(t, posts, Where(Cond{"title": "First"})).Get("author")
		expectID(t, author, 1)
		authorPosts, _ := field(author, "posts").([]any)
		if len(authorPosts) != 2 {
			t.Errorf("author.posts %s", show(plainOf(field(author, "posts"))))
		}
	}
	t.Run("persists relations defined on runtime", func(t *testing.T) {
		store := NewMemoryStorage()
		users, posts, p := blog(store)
		create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"}), create(t, posts, M{"title": "Second"})}})
		ok(t, p.Flush())
		users, posts, p = blog(store)
		ok(t, p.Err())
		checkBlog(t, users, posts)
	})
	t.Run("persists relations defined in user code", func(t *testing.T) {
		store := NewMemoryStorage()
		users, posts, p := blog(store)
		create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"}), create(t, posts, M{"title": "Second"})}})
		checkBlog(t, users, posts)
		ok(t, p.Flush())
		users, posts, _ = blog(store)
		checkBlog(t, users, posts)
	})

	coerceDate := func() *zschema {
		return &zschema{parse: func(v any, path []any, is *[]Issue) any {
			switch x := v.(type) {
			case time.Time:
				return x
			case string:
				d, err := time.Parse(time.RFC3339Nano, x)
				if err != nil {
					return zIssue(is, path, "invalid date")
				}
				return d
			}
			return zIssue(is, path, "invalid date")
		}}
	}
	t.Run("passes hydrated records through the schema", func(t *testing.T) {
		store := NewMemoryStorage()
		page := func() (*Collection, *Persister) {
			reload()
			p := Persist(store)
			return NewCollection(zObject(zf("id", zNumber()), zf("createdAt", coerceDate())), p), p
		}
		users, p := page()
		create(t, users, M{"id": 1, "createdAt": "2024-01-01T00:00:00.000Z"})
		ok(t, p.Flush())
		users, _ = page()
		d, isDate := first(t, users, byID(1)).Get("createdAt").(time.Time)
		if !isDate || d.UTC().Format("2006-01-02T15:04:05.000Z") != "2024-01-01T00:00:00.000Z" {
			t.Errorf("createdAt %v", first(t, users, byID(1)).Get("createdAt"))
		}
	})
	t.Run("persists a required relation", func(t *testing.T) {
		store := NewMemoryStorage()
		page := func() (*Collection, *Collection, *Persister) {
			reload()
			userSchema := zObject(zf("id", zNumber()), zf("createdAt", coerceDate()))
			p := Persist(store)
			users := NewCollection(userSchema, p)
			wishlists := NewCollection(zObject(zf("id", zNumber()), zf("user", userSchema)), p)
			ok(t, wishlists.DefineRelations(One("user", users)))
			return users, wishlists, p
		}
		users, wishlists, p := page()
		user := create(t, users, M{"id": 1, "createdAt": "2024-01-01T00:00:00.000Z"})
		create(t, wishlists, M{"id": 1, "user": user})
		ok(t, p.Flush())
		_, wishlists, p = page()
		ok(t, p.Err())
		w := first(t, wishlists, byID(1))
		if w.Get("id") != 1.0 || w.Get("user.id") != 1.0 {
			t.Errorf("wishlist %s", w)
		}
		if _, isDate := w.Get("user.createdAt").(time.Time); !isDate {
			t.Errorf("user.createdAt %T", w.Get("user.createdAt"))
		}
	})
	t.Run("persists a unique relation", func(t *testing.T) {
		store := NewMemoryStorage()
		page := func() (*Collection, *Collection, *Persister) {
			reload()
			userSchema := zObject(zf("id", zNumber()))
			p := Persist(store)
			users := NewCollection(userSchema, p)
			wishlists := NewCollection(zObject(zf("id", zNumber()), zf("user", userSchema)), p)
			ok(t, wishlists.DefineRelations(One("user", users, Unique())))
			return users, wishlists, p
		}
		users, wishlists, p := page()
		create(t, wishlists, M{"id": 1, "user": create(t, users, M{"id": 1})})
		ok(t, p.Flush())
		_, wishlists, p = page()
		ok(t, p.Err())
		expectEqual(t, wishlists.All(), A{M{"id": 1, "user": M{"id": 1}}})
	})
	t.Run("hydrates the collection synchronously", func(t *testing.T) {
		store := NewMemoryStorage()
		reload()
		p := Persist(store)
		users := NewCollection(idSchema(), p)
		create(t, users, M{"id": 1})
		ok(t, p.Flush())
		reload()
		if n := NewCollection(idSchema(), Persist(store)).Count(); n != 1 {
			t.Errorf("Hydrated records are available after construction: %d", n)
		}
	})
	t.Run("keeps the state in files", func(t *testing.T) {
		store := DirStorage{Dir: t.TempDir()}
		reload()
		p := Persist(store)
		users := NewCollection(nameSchema(), p)
		create(t, users, M{"id": 1, "name": "John"})
		ok(t, p.Flush())
		raw, found := store.GetItem(collectionKey(users))
		if !found || !strings.Contains(raw, `"__metadata__":{"primaryKey":"`+users.All()[0].PrimaryKey()+`"}`) {
			t.Errorf("stored %q", raw)
		}
		reload()
		expectEqual(t, NewCollection(nameSchema(), Persist(store)).All(), A{M{"id": 1, "name": "John"}})
	})
	t.Run("reports a state of another collection", func(t *testing.T) {
		store := NewMemoryStorage()
		reload()
		users := NewCollection(idSchema())
		ok(t, store.SetItem(collectionKey(users), `{"version":2,"collectionId":5,"records":[]}`))
		reload()
		p := Persist(store)
		NewCollection(idSchema(), p)
		expectError(t, p.Err(), `parsed a state of an unknown collection "5"`)
	})
}
