package data

// Tests of the Go API around the port: value conversion, records, drafts, hooks and
// schemas.

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type userStruct struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Tags    []string `json:"tags"`
	Ignored string   `json:"-"`
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{int8(1), "1"}, {int16(2), "2"}, {int32(3), "3"}, {int64(4), "4"}, {uint(5), "5"},
		{uint8(6), "6"}, {uint16(7), "7"}, {uint32(8), "8"}, {uint64(9), "9"}, {float32(1.5), "1.5"},
		{json.Number("12"), "12"}, {json.RawMessage(`{"b":1,"a":2}`), `{"b":1,"a":2}`},
		{map[string]int{"b": 1, "a": 2}, `{"a":2,"b":1}`}, {[]int{1, 2}, "[1,2]"}, {[2]string{"x", "y"}, `["x","y"]`},
		{userStruct{ID: 1, Name: "John", Tags: []string{"a"}}, `{"id":1,"name":"John","tags":["a"]}`},
		{&userStruct{ID: 2}, `{"id":2,"name":"","tags":null}`}, {(*userStruct)(nil), "null"},
		{map[string]any(nil), "null"}, {[]any(nil), "[]"}, {Cond{"a": 1}, `{"a":1}`},
		{time.Date(2024, 1, 2, 3, 4, 5, 6e6, time.UTC), `"2024-01-02T03:04:05.006Z"`},
	}
	for _, c := range cases {
		if got := stringify(normalize(c.in)); got != c.want {
			t.Errorf("normalize(%#v) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestRecordAPI(t *testing.T) {
	users := NewCollection(nil)
	if users.ID() == 0 {
		t.Error("no id")
	}
	r := create(t, users, userStruct{ID: 1, Name: "John", Tags: []string{"a", "b"}})
	if r.PrimaryKey() == "" || !IsRecord(r) || IsRecord(map[string]any{}) {
		t.Error("record identity")
	}
	if v, ok := r.LookupPath([]any{"tags", 1}); !ok || v != "b" {
		t.Errorf("tags.1 %v", v)
	}
	if _, ok := r.Lookup("missing"); ok {
		t.Error("missing is defined")
	}
	if r.Get("missing") != nil || r.Get("tags.length") != 2.0 {
		t.Error("Get")
	}
	b, err := json.Marshal(r)
	if err != nil || string(b) != `{"id":1,"name":"John","tags":["a","b"]}` {
		t.Errorf("json %s %v", b, err)
	}
	if r.String() != string(b) {
		t.Errorf("String %s", r)
	}
	var u userStruct
	ok(t, r.Decode(&u))
	if u.ID != 1 || u.Name != "John" || len(u.Tags) != 2 {
		t.Errorf("decoded %+v", u)
	}
	var nilRecord *Record
	if _, ok := nilRecord.Lookup("x"); ok {
		t.Error("nil record")
	}
}

func TestDraftAPI(t *testing.T) {
	users := NewCollection(nil)
	r := create(t, users, M{"id": 1, "address": M{"city": "Kyiv", "zip": 1}, "tags": A{"a", "b", "c"}})
	next := update(t, users, r, func(d *Draft) {
		if d.Len("tags") != 3 || d.Get("address.city") != "Kyiv" || d.Get("nope") != nil {
			t.Error("reads")
		}
		if _, defined := d.Lookup("address.nope"); defined {
			t.Error("address.nope is defined")
		}
		d.Delete("address.zip")
		d.Delete("tags.0")
		removed := d.Splice("tags", 1, 1, "x", "y")
		expectEqual(t, removed, A{"b"})
		d.Push("tags", "z")
		d.Set("tags.length", 3)
		d.Delete("")
	})
	expectEqual(t, next, M{"id": 1, "address": M{"city": "Kyiv"}, "tags": A{undefined, "x", "y"}})

	fails := func(name string, fn UpdateFunc, want string) {
		t.Run(name, func(t *testing.T) {
			_, err := users.Update(next, fn)
			var te *TypeError
			if !errors.As(err, &te) || !strings.Contains(err.Error(), want) {
				t.Errorf("got %v, want a TypeError with %q", err, want)
			}
		})
	}
	fails("set on missing", func(d *Draft) { d.Set("a.b.c", 1) }, "Cannot read properties of undefined (reading 'b')")
	fails("set under missing", func(d *Draft) { d.Set("a.b", 1) }, "Cannot set properties of undefined (setting 'b')")
	fails("set on a string", func(d *Draft) { d.Set("address.city.x", 1) }, "Cannot create property 'x' on string 'Kyiv'")
	fails("delete under missing", func(d *Draft) { d.Delete("a.b") }, "Cannot convert undefined or null to object")
	fails("push on missing", func(d *Draft) { d.Push("a", 1) }, "Cannot read properties of undefined (reading 'push')")
	fails("push on an object", func(d *Draft) { d.Push("address", 1) }, "draft.address.push is not a function")
	fails("splice on an object", func(d *Draft) { d.Splice("address", 0, 1) }, "draft.address.splice is not a function")
	fails("set the root", func(d *Draft) { d.SetPath(nil, 1) }, "Cannot assign to the draft itself")
	t.Run("array keys", func(t *testing.T) {
		_, err := users.Update(next, func(d *Draft) { d.Set("tags.x", 1) })
		var e *Error
		if !errors.As(err, &e) || err.Error() != "Only supports setting array indices and the 'length' property." {
			t.Errorf("got %v", err)
		}
	})
	t.Run("invalid targets", func(t *testing.T) {
		if _, err := users.Update("x", func(*Draft) {}); err == nil {
			t.Error("update")
		}
		if _, err := users.Delete(1); err == nil {
			t.Error("delete")
		}
	})
}

func TestRelationalSetter(t *testing.T) {
	users, posts := usersPosts(t, nil, true)
	user := create(t, users, M{"id": 1, "posts": A{}})
	post := create(t, posts, M{"title": "First", "author": user})
	_, err := posts.Update(post, func(d *Draft) { d.Set("author.posts", A{}) })
	var re *RelationError
	if !errors.As(err, &re) || re.Code != UnexpectedSetExpression || !strings.Contains(re.Message, `Failed to set property "posts" on collection (`) {
		t.Errorf("got %v", err)
	}
	rel := user.relations.get("posts")
	if keys := rel.ForeignKeys(); len(keys) != 1 || keys[0] != post.PrimaryKey() {
		t.Errorf("foreign keys %v", keys)
	}
	// An update through a relation updates the foreign record.
	update(t, posts, post, func(d *Draft) { d.Set("author.id", 7) })
	expectEqual(t, first(t, users, nil).Get("id"), 7)
	// es-toolkit's set creates what is missing in the foreign record.
	fresh := &Draft{root: newDraft(&Object{}, nil, nil, &finalities{})}
	fresh.setCreating([]any{"a", "b"}, 1)
	fresh.setCreating([]any{"list", 0}, 2)
	expectEqual(t, currentValue(fresh.root.value()), M{"a": M{"b": 1}, "list": A{2}})
}

func TestHooksAPI(t *testing.T) {
	users := NewCollection(idSchema())
	var order []string
	users.Hooks.OnDelete(func(*DeleteEvent) { order = append(order, "on") })
	users.Hooks.EarlyOnDelete(func(*DeleteEvent) { order = append(order, "early") })
	users.Hooks.OnDelete(func(*DeleteEvent) { order = append(order, "once") }, Once())
	remove := users.Hooks.OnDelete(func(*DeleteEvent) { order = append(order, "removed") })
	remove()
	users.Hooks.EarlyOnUpdate(func(e *UpdateEvent) { e.StopImmediatePropagation() })
	users.Hooks.OnUpdate(func(*UpdateEvent) { order = append(order, "update") })
	if users.Hooks.ListenerCount("delete") != 3 || users.Hooks.ListenerCount("update") != 2 || users.Hooks.ListenerCount("") != 5 || users.Hooks.ListenerCount("x") != 0 {
		t.Errorf("counts %d %d", users.Hooks.ListenerCount("delete"), users.Hooks.ListenerCount(""))
	}
	createMany(t, users, 2, func(i int) any { return M{"id": i} })
	update(t, users, byID(0), func(d *Draft) { d.Set("id", 5) })
	check[[]*Record](t)(users.DeleteMany(nil))
	if got := strings.Join(order, " "); got != "early on once early on" {
		t.Errorf("order %q", got)
	}
}

func TestSchemas(t *testing.T) {
	schema, err := JSONSchema(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","required":["id"],"properties":{"id":{"type":"integer"},"tags":{"type":"array","items":{"type":"string"}}}}`)
	ok(t, err)
	users := NewCollection(schema)
	create(t, users, M{"id": 1, "tags": A{"a"}})
	_, err = users.Create(M{"id": "x", "tags": A{1}})
	var oe *OperationError
	var ve *ValidationError
	if !errors.As(err, &oe) || oe.Code != InvalidInitialValues || !errors.As(err, &ve) || len(ve.Issues) != 2 {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(ve.Error(), "id: must be integer") || !strings.Contains(ve.Error(), "tags/0") && !strings.Contains(ve.Error(), "tags.0: must be string") {
		t.Errorf("issues %q", ve.Error())
	}
	_, err = users.Update(byID(1), func(d *Draft) { d.Set("id", "x") })
	expectError(t, err, "resulting record does not match the schema")
	for _, s := range []any{[]byte(`{"type":"object"}`), json.RawMessage(`{"type":"object"}`), map[string]any{"type": "object"}} {
		if _, err := JSONSchema(s); err != nil {
			t.Error(err)
		}
	}
	for _, s := range []any{`{`, []byte(`[`), json.RawMessage(`x`), `{"type":"object","properties":{"a":{"$ref":"#/nope"}}}`} {
		if _, err := JSONSchema(s); err == nil {
			t.Errorf("schema %s compiled", s)
		}
	}
	_, err = NewCollection(SchemaFunc(func(any) (any, error) { return "x", nil })).Create(M{})
	expectError(t, err, `Failed to create a record with initial values ({}): expected the record to be an object or an array`)
	_, err = NewCollection(SchemaFunc(func(any) (any, error) { return nil, errors.New("bad") })).CreateMany(2, func(int) any { return M{} })
	if !errors.As(err, &oe) || oe.Code != UnexpectedError || errors.Unwrap(err) == nil {
		t.Errorf("createMany %v", err)
	}
}

func TestFormatMessage(t *testing.T) {
	if got := formatMessage("%s %d %i %j %o %% %x %s", "a", 1, 2.5, M{"a": 1}, A{1}, "b"); got != `a 1 2.5 {"a":1} [1] % %x b` {
		t.Errorf("got %q", got)
	}
	if got := formatMessage("%s|%s|%s", []string{"a", "b"}, M{}, 3); got != "a,b|[object Object]|3" {
		t.Errorf("got %q", got)
	}
}
