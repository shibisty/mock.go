package openai

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mock"
	"mock/openapi"
)

func TestHandlers(t *testing.T) {
	m, err := New(openapi.Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv := mock.NewServer(Handlers(m)...)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	req, _ := http.NewRequest("POST", BaseURL+"/chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer sk-test")
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != 200 || body["object"] != "chat.completion" {
		t.Errorf("%d %v", resp.StatusCode, body)
	}
	req, _ = http.NewRequest("POST", BaseURL+"/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer sk-test")
	req.Header.Set("Content-Type", "application/json")
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 || !strings.Contains(resp.Header.Get("sl-violations"), "messages") {
		t.Errorf("%d %v", resp.StatusCode, resp.Header)
	}
	// The second mock reuses the loaded operations.
	if _, err := New(openapi.Options{Dynamic: true, Seed: "1"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(Spec()[:200]), "version: "+SpecVersion) {
		t.Error("spec version")
	}
}
