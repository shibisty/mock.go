// Package toxiproxy is Toxiproxy 2.13.0 (https://github.com/Shopify/toxiproxy) in mock.go:
// TCP proxies that put network failures between a client and a server — latency,
// bandwidth limits, timeouts, connection resets, sliced or truncated data — controlled
// through Toxiproxy's HTTP API, so its clients (the client package here, toxiproxy-cli,
// the Ruby, Python, Java ... clients) work with it.
//
// Put a proxy in front of a mock server (mock.NewHTTPServer, mock serve, a preset) to see
// how the code under test handles a slow or broken network:
//
//	api := toxiproxy.NewServer(toxiproxy.NewMetricsContainer(), zerolog.Nop())
//	go api.Listen("localhost:8474")
//	c := client.NewClient("localhost:8474") // client "mock/toxiproxy/client"
//	p, _ := c.CreateProxy("stripe", "localhost:26379", mockAddr)
//	p.AddToxic("", "latency", "downstream", 1, client.Attributes{"latency": 1000})
//
// The toxics are those of Toxiproxy (package toxics): latency, bandwidth, slow_close,
// timeout, reset_peer, slicer, limit_data and noop. The port follows Toxiproxy's code and
// passes its tests; the differences: the router is net/http's (same routes, statuses and
// bodies), logs are written by a small zerolog-compatible logger, and the Prometheus
// metrics (/metrics, -proxy-metrics, -runtime-metrics) are left out.
package toxiproxy
