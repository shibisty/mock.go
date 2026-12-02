package toxiproxy_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"mock"
	"mock/internal/zerolog"
	"mock/toxiproxy"
	toxiclient "mock/toxiproxy/client"
)

// A mock API behind a proxy that adds 200ms of latency to every response.
func Example() {
	api := httptest.NewServer(mock.NewHTTPServer(mock.Get("/v1/balance", func(*mock.Context) *mock.Response {
		return mock.JSON(map[string]any{"available": 100})
	})))
	defer api.Close()

	control := toxiproxy.NewServer(toxiproxy.NewMetricsContainer(), zerolog.Nop())
	controlHTTP := httptest.NewServer(control.Routes())
	defer controlHTTP.Close()
	defer control.Collection.Clear()

	c := toxiclient.NewClient(controlHTTP.URL)
	proxy, err := c.CreateProxy("api", "127.0.0.1:0", strings.TrimPrefix(api.URL, "http://"))
	if err != nil {
		panic(err)
	}
	if _, err := proxy.AddToxic("slow", "latency", "downstream", 1, toxiclient.Attributes{"latency": 200}); err != nil {
		panic(err)
	}

	start := time.Now()
	resp, err := http.Get("http://" + proxy.Listen + "/v1/balance")
	if err != nil {
		panic(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	fmt.Println(string(body), time.Since(start) >= 200*time.Millisecond)
	// Output: {"available":100} true
}
