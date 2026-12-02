package openapi_test

import (
	"fmt"
	"io"
	"strings"

	"mock"
	"mock/openapi"
)

const petstore = `
openapi: 3.0.3
info: {title: Petstore, version: "1.0"}
servers: [{url: "https://petstore.example.com/v1"}]
paths:
  /pets/{id}:
    get:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses:
        "200":
          description: A pet
          content:
            application/json:
              schema:
                type: object
                required: [id, name]
                properties:
                  id: {type: integer, format: int64}
                  name: {type: string, example: Rex}
        "404":
          description: Not found
`

func Example() {
	m, err := openapi.New([]byte(petstore), openapi.Options{})
	if err != nil {
		panic(err)
	}
	srv := mock.NewServer(m.Handler("https://petstore.example.com/v1"))
	if err := srv.Listen(); err != nil {
		panic(err)
	}
	defer srv.Close()

	for _, target := range []string{"/pets/7", "/pets/seven"} {
		resp, err := srv.Client().Get("https://petstore.example.com/v1" + target)
		if err != nil {
			panic(err)
		}
		body, _ := io.ReadAll(resp.Body)
		fmt.Println(resp.StatusCode, strings.TrimSpace(string(body)))
	}
	// Output:
	// 200 {"id":-9007199254740991,"name":"Rex"}
	// 422 {"type":"https://stoplight.io/prism/errors#UNPROCESSABLE_ENTITY","title":"Invalid request","status":422,"detail":"Your request is not valid and no HTTP validation response was found in the spec, so Prism is generating this error for you.","validation":[{"location":["path","id"],"severity":"Error","code":"type","message":"Request path parameter id must be integer"}]}
}
