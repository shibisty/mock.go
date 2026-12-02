package data

// Ports of tests/hooks/{create,delete,update}.test.ts.

import (
	"strings"
	"testing"
)

func TestHooksCreate(t *testing.T) {
	t.Run("invokes the create hook when a new record is created", func(t *testing.T) {
		users := NewCollection(idSchema())
		var events []*CreateEvent
		users.Hooks.OnCreate(func(e *CreateEvent) { events = append(events, e) })
		create(t, users, M{"id": 1})
		create(t, users, M{"id": 2})
		if len(events) != 2 {
			t.Fatalf("%d calls", len(events))
		}
		for i, e := range events {
			expectEqual(t, e.InitialValues, M{"id": i + 1})
			expectEqual(t, e.Record, M{"id": i + 1})
			if e.Restored {
				t.Error("restored")
			}
		}
	})
	t.Run("differentiates between initial values and the created record", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("name", zString().optional()), zf("subscribed", zBool().withDefault(false))))
		var events []*CreateEvent
		users.Hooks.OnCreate(func(e *CreateEvent) { events = append(events, e) })
		create(t, users, M{"id": 1})
		create(t, users, M{"id": 2, "name": "John"})
		create(t, users, M{"id": 3, "subscribed": true})
		want := []struct{ initial, record M }{
			{M{"id": 1}, M{"id": 1, "subscribed": false}},
			{M{"id": 2, "name": "John"}, M{"id": 2, "name": "John", "subscribed": false}},
			{M{"id": 3, "subscribed": true}, M{"id": 3, "subscribed": true}},
		}
		if len(events) != 3 {
			t.Fatalf("%d calls", len(events))
		}
		for i, w := range want {
			expectEqual(t, events[i].InitialValues, w.initial)
			expectEqual(t, events[i].Record, w.record)
		}
	})
}

func TestHooksDelete(t *testing.T) {
	collect := func(users *Collection, fn func(*DeleteEvent)) *[]*DeleteEvent {
		var events []*DeleteEvent
		users.Hooks.OnDelete(func(e *DeleteEvent) {
			events = append(events, e)
			if fn != nil {
				fn(e)
			}
		})
		return &events
	}
	deleted := func(t *testing.T, events []*DeleteEvent, want ...int) {
		t.Helper()
		if len(events) != len(want) {
			t.Fatalf("%d calls, want %d", len(events), len(want))
		}
		for i, id := range want {
			expectEqual(t, events[i].DeletedRecord, M{"id": id})
		}
	}
	between := Where(Cond{"id": func(v any) bool { return num(v) >= 2 && num(v) <= 4 }})
	t.Run("invokes the delete hook when a record is deleted", func(t *testing.T) {
		users := NewCollection(idSchema())
		events := collect(users, nil)
		createMany(t, users, 5, func(i int) any { return M{"id": i + 1} })
		check[*Record](t)(users.Delete(byID(2)))
		deleted(t, *events, 2)
	})
	t.Run("invokes the delete hook in the opposite order for every deleted record", func(t *testing.T) {
		users := NewCollection(idSchema())
		events := collect(users, nil)
		createMany(t, users, 5, func(i int) any { return M{"id": i + 1} })
		check[[]*Record](t)(users.DeleteMany(between))
		deleted(t, *events, 4, 3, 2)
	})
	t.Run("does not delete the record if the delete event is prevented", func(t *testing.T) {
		users := NewCollection(idSchema())
		events := collect(users, func(e *DeleteEvent) { e.PreventDefault() })
		createMany(t, users, 3, func(i int) any { return M{"id": i + 1} })
		check[*Record](t)(users.Delete(byID(2)))
		deleted(t, *events, 2)
		expectEqual(t, users.All(), ids(1, 2, 3))
	})
	t.Run("allows preventing the default for specific records", func(t *testing.T) {
		users := NewCollection(idSchema())
		events := collect(users, func(e *DeleteEvent) {
			if e.DeletedRecord.Get("id") == 3.0 {
				e.PreventDefault()
			}
		})
		createMany(t, users, 5, func(i int) any { return M{"id": i + 1} })
		check[[]*Record](t)(users.DeleteMany(between))
		deleted(t, *events, 4, 3, 2)
		expectEqual(t, users.All(), ids(1, 3, 5))
	})
	t.Run("invokes the delete hook for every record when clearing the collection", func(t *testing.T) {
		users := NewCollection(idSchema())
		events := collect(users, nil)
		createMany(t, users, 4, func(i int) any { return M{"id": i + 1} })
		ok(t, users.Clear())
		if len(*events) != 4 {
			t.Errorf("%d calls", len(*events))
		}
		expectEqual(t, users.All(), A{})
	})
}

type updateCall struct {
	prev, next any
	path       string
	prevValue  any
	nextValue  any
}

func expectUpdate(t *testing.T, e *UpdateEvent, want updateCall) {
	t.Helper()
	if !IsRecord(e.PrevRecord) || !IsRecord(e.NextRecord) {
		t.Error("prevRecord and nextRecord must be records")
	}
	expectEqual(t, e.PrevRecord, want.prev, "prevRecord")
	expectEqual(t, e.NextRecord, want.next, "nextRecord")
	if got := pathString(e.Path); got != want.path {
		t.Errorf("path %q, want %q", got, want.path)
	}
	expectEqual(t, e.PrevValue, want.prevValue, "prevValue")
	expectEqual(t, e.NextValue, want.nextValue, "nextValue")
}

func collectUpdates(c *Collection) *[]*UpdateEvent {
	var events []*UpdateEvent
	c.Hooks.OnUpdate(func(e *UpdateEvent) { events = append(events, e) })
	return &events
}

func countryUsers(t *testing.T, withName bool) (*Collection, *Collection) {
	countrySchema := zObject(zf("code", zString()))
	fields := []zfield{zf("country", countrySchema.optional())}
	if withName {
		fields = append([]zfield{zf("name", zString())}, fields...)
	}
	users := NewCollection(zObject(fields...))
	countries := NewCollection(countrySchema)
	ok(t, users.DefineRelations(One("country", countries)))
	return users, countries
}

func TestHooksUpdate(t *testing.T) {
	t.Run("invokes the update hook for a root property update", func(t *testing.T) {
		users := NewCollection(idSchema())
		events := collectUpdates(users)
		user := create(t, users, M{"id": 1})
		update(t, users, user, func(d *Draft) { d.Set("id", 123) })
		if len(*events) != 1 {
			t.Fatalf("%d calls", len(*events))
		}
		expectUpdate(t, (*events)[0], updateCall{M{"id": 1}, M{"id": 123}, "id", 1, 123})
	})
	t.Run("invokes the update hook for a nested property update", func(t *testing.T) {
		users := NewCollection(zObject(zf("billing", zObject(zf("address", zObject(zf("street", zString())))))))
		events := collectUpdates(users)
		user := create(t, users, M{"billing": M{"address": M{"street": "Baker"}}})
		update(t, users, user, func(d *Draft) { d.Set("billing.address.street", "Sunwell") })
		if len(*events) != 1 {
			t.Fatalf("%d calls", len(*events))
		}
		expectUpdate(t, (*events)[0], updateCall{
			M{"billing": M{"address": M{"street": "Baker"}}}, M{"billing": M{"address": M{"street": "Sunwell"}}},
			"billing.address.street", "Baker", "Sunwell"})
	})
	t.Run("invokes the update hook when updating a relational key", func(t *testing.T) {
		users, countries := countryUsers(t, false)
		events := collectUpdates(users)
		user := create(t, users, M{"country": create(t, countries, M{"code": "us"})})
		update(t, users, user, func(d *Draft) { d.Set("country", create(t, countries, M{"code": "uk"})) })
		if len(*events) != 1 {
			t.Fatalf("%d calls", len(*events))
		}
		expectUpdate(t, (*events)[0], updateCall{
			M{"country": M{"code": "us"}}, M{"country": M{"code": "uk"}}, "country", M{"code": "us"}, M{"code": "uk"}})
	})
	t.Run("treats updates through relational keys like foreign record updates", func(t *testing.T) {
		users, countries := countryUsers(t, false)
		usersEvents := collectUpdates(users)
		countriesEvents := collectUpdates(countries)
		user := create(t, users, M{"country": create(t, countries, M{"code": "us"})})
		update(t, users, user, func(d *Draft) { d.Set("country.code", "uk") })
		if len(*usersEvents) != 0 {
			t.Errorf("users hook called %d times", len(*usersEvents))
		}
		if len(*countriesEvents) != 1 {
			t.Fatalf("countries hook called %d times", len(*countriesEvents))
		}
		expectUpdate(t, (*countriesEvents)[0], updateCall{M{"code": "us"}, M{"code": "uk"}, "code", "us", "uk"})
	})
	t.Run("combines the owner updates and the relational key update", func(t *testing.T) {
		users, countries := countryUsers(t, true)
		usersEvents := collectUpdates(users)
		collectUpdates(countries)
		user := create(t, users, M{"name": "John", "country": create(t, countries, M{"code": "us"})})
		update(t, users, user, func(d *Draft) {
			d.Set("name", "Johnatan")
			d.Set("country", create(t, countries, M{"code": "uk"}))
		})
		if len(*usersEvents) != 2 {
			t.Fatalf("%d calls", len(*usersEvents))
		}
		prev := M{"name": "John", "country": M{"code": "us"}}
		next := M{"name": "Johnatan", "country": M{"code": "uk"}}
		expectUpdate(t, (*usersEvents)[0], updateCall{prev, next, "name", "John", "Johnatan"})
		expectUpdate(t, (*usersEvents)[1], updateCall{prev, next, "country", M{"code": "us"}, M{"code": "uk"}})
	})
	t.Run("combines the owner updates and deep foreign record updates", func(t *testing.T) {
		users, countries := countryUsers(t, true)
		usersEvents := collectUpdates(users)
		countriesEvents := collectUpdates(countries)
		user := create(t, users, M{"name": "John", "country": create(t, countries, M{"code": "us"})})
		update(t, users, user, func(d *Draft) {
			d.Set("name", "Johnatan")
			d.Set("country.code", "uk")
		})
		if len(*usersEvents) != 1 || len(*countriesEvents) != 1 {
			t.Fatalf("%d users calls, %d countries calls", len(*usersEvents), len(*countriesEvents))
		}
		expectUpdate(t, (*usersEvents)[0], updateCall{
			M{"name": "John", "country": M{"code": "us"}}, M{"name": "Johnatan", "country": M{"code": "uk"}}, "name", "John", "Johnatan"})
		expectUpdate(t, (*countriesEvents)[0], updateCall{M{"code": "us"}, M{"code": "uk"}, "code", "us", "uk"})
	})
	t.Run("invokes the update hook for each change in the root-level draft", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("name", zString().optional())))
		events := collectUpdates(users)
		user := create(t, users, M{"id": 1})
		update(t, users, user, func(d *Draft) {
			d.Set("id", 2)
			d.Set("name", "John")
		})
		if len(*events) != 2 {
			t.Fatalf("%d calls", len(*events))
		}
		expectUpdate(t, (*events)[0], updateCall{M{"id": 1}, M{"id": 2, "name": "John"}, "id", 1, 2})
		expectUpdate(t, (*events)[1], updateCall{M{"id": 1}, M{"id": 2, "name": "John"}, "name", undefined, "John"})
	})
	streetSchema := func() *zschema {
		return zObject(zf("id", zNumber()), zf("address", zObject(zf("street", zObject(zf("name", zString()), zf("houseNumber", zNumber()))))))
	}
	baker := M{"id": 1, "address": M{"street": M{"name": "Baker", "houseNumber": 123}}}
	t.Run("invokes the update hook for each change in a nested draft", func(t *testing.T) {
		users := NewCollection(streetSchema())
		events := collectUpdates(users)
		user := create(t, users, baker)
		update(t, users, user, func(d *Draft) { d.Set("address.street", M{"name": "Sunwell", "houseNumber": 456}) })
		if len(*events) != 1 {
			t.Fatalf("%d calls", len(*events))
		}
		expectUpdate(t, (*events)[0], updateCall{baker, M{"id": 1, "address": M{"street": M{"name": "Sunwell", "houseNumber": 456}}},
			"address.street", M{"name": "Baker", "houseNumber": 123}, M{"name": "Sunwell", "houseNumber": 456}})
	})
	t.Run("prevents certain updates via the update hook", func(t *testing.T) {
		users := NewCollection(streetSchema())
		users.Hooks.OnUpdate(func(e *UpdateEvent) {
			if pathString(e.Path) == "address.street.name" {
				e.PreventDefault()
			}
		})
		user := create(t, users, baker)
		expectEqual(t, update(t, users, user, func(d *Draft) {
			d.Set("id", 2)
			d.Set("address.street.name", "Sunwell")
			d.Set("address.street.houseNumber", 456)
		}), M{"id": 2, "address": M{"street": M{"name": "Baker", "houseNumber": 456}}})
	})
}

// The order mutative finalizes drafts in: nested drafts first, the latest created first.
func TestUpdatePatchOrder(t *testing.T) {
	users := NewCollection(zObject(zf("id", zNumber()), zf("a", zObject(zf("x", zNumber()))), zf("b", zObject(zf("y", zNumber())))))
	var paths []string
	users.Hooks.OnUpdate(func(e *UpdateEvent) { paths = append(paths, pathString(e.Path)) })
	user := create(t, users, M{"id": 1, "a": M{"x": 1}, "b": M{"y": 1}})
	update(t, users, user, func(d *Draft) {
		d.Set("id", 2)
		d.Set("a.x", 2)
		d.Set("b.y", 2)
	})
	if got := strings.Join(paths, " "); got != "b.y a.x id" {
		t.Errorf("order %q", got)
	}
}
