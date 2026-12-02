package openapi

import (
	"net/http/httptest"
	"strings"
	"testing"

	"mock/internal/jsonv"
)

const circularDoc = `openapi: 3.0.0
info: {title: t, version: '1'}
x-json-schema-faker:
  max-items: 2
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Pet'
components:
  schemas:
    Pet:
      type: object
      required: [name, kind, child]
      properties:
        name: {type: string, x-faker: person.firstName}
        kind: {type: string, enum: [cat, dog]}
        password: {type: string, writeOnly: true}
        tags: {type: array, items: {type: string, format: email}}
        child:
          $ref: '#/components/schemas/Pet'
`

func dynamicBody(t *testing.T, doc, seed string) string {
	t.Helper()
	m, err := New([]byte(doc), Options{Dynamic: true, Seed: seed})
	if err != nil {
		t.Fatal(err)
	}
	res := m.respond(httptest.NewRequest("GET", "/pets", nil))
	if res.status != 200 {
		t.Fatalf("status %d: %s", res.status, res.body)
	}
	// A required circular property cannot be satisfied: json-schema-faker stops after a
	// few levels and Prism reports the violation, as here.
	return string(res.body)
}

func TestDynamicSeed(t *testing.T) {
	a := dynamicBody(t, circularDoc, "abc")
	if b := dynamicBody(t, circularDoc, "abc"); a != b {
		t.Errorf("the same seed gave\n%s\n%s", a, b)
	}
	if c := dynamicBody(t, circularDoc, "xyz"); c == a {
		t.Errorf("another seed gave the same body %s", c)
	}
	top, _ := jsonv.Parse(a)
	if o, ok := top.(*jsonv.Object); !ok || o.Has("password") || !o.Has("child") || !o.Has("tags") {
		t.Errorf("body %s", a)
	}
	if d := dynamicBody(t, circularDoc, ""); d == "" {
		t.Error("no body without a seed")
	}
}

func TestDynamicStripFails(t *testing.T) {
	doc := strings.Replace(circularDoc, "$ref: '#/components/schemas/Pet'\ncomponents", "{type: string, writeOnly: true}\ncomponents", 1)
	m, err := New([]byte(doc), Options{Dynamic: true})
	if err != nil {
		t.Fatal(err)
	}
	res := m.respond(httptest.NewRequest("GET", "/pets", nil))
	if res.status != 500 {
		t.Errorf("status %d: %s", res.status, res.body)
	}
}
