// Package data is a port of @msw/data (https://github.com/mswjs/data) 1.1.9: collections
// of records described by a schema, queried and updated like a small database, so that
// mocked APIs keep state.
//
//	users := data.NewCollection(schema)
//	john, _ := users.Create(map[string]any{"id": 1, "name": "John"})
//	same, _ := users.FindFirst(data.Where(data.Cond{"id": 1}))
//	users.Update(john, func(d *data.Draft) { d.Set("name", "Johnatan") })
//
// Records hold JavaScript-like values: float64 numbers, *Object for objects (property
// order is kept), []any for arrays, and *Record for related records. Relations
// (DefineRelations with One and Many) resolve to the current foreign records whenever they
// are read. Updates go through a Draft, and every change is reported to the update hooks
// as mutative reports it, so a hook can revert it.
//
// The port is checked against recordings of @msw/data, mutative and V8 (testdata/data).
// Collections are not safe for concurrent use.
package data
