package mock

import (
	"io"
	"net/http"
	"testing"
)

func TestSmoke(t *testing.T) {
	srv := NewServer(Get("https://api.example.com/user/:id", func(c *Context) *Response {
		return JSON(map[string]string{"id": c.Param("id")})
	}))
	if err := srv.Listen(ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	resp, err := srv.Client().Get("https://api.example.com/user/42")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(b) != `{"id":"42"}` || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %q %v", resp.StatusCode, b, resp.Header)
	}
	if _, err := srv.Client().Get("https://api.example.com/nope"); err == nil {
		t.Fatal("expected an error for an unhandled request")
	}
	_ = http.MethodGet
}
