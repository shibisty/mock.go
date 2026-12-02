package mock

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestMain reports how many of the MSW tests with recorded exchanges the Go tests port.
func TestMain(m *testing.M) {
	code := m.Run()
	if exchangesByTest != nil && testing.Verbose() {
		total := 0
		var missing []string
		for name := range exchangesByTest {
			if isPortable(name) {
				total++
				if !portedTests[name] {
					missing = append(missing, name)
				}
			}
		}
		if os.Getenv("MOCK_LIST_MISSING") != "" {
			sort.Strings(missing)
			fmt.Println(strings.Join(missing, "\n"))
		}
		fmt.Printf("MSW exchange tests ported: %d of %d (HTTP and GraphQL, Node.js); not yet: %d\n", total-len(missing), total, len(missing))
	}
	os.Exit(code)
}

// isPortable excludes MSW tests of features mock does not have yet (WebSocket, GraphQL
// subscriptions), browser tests (the worker; server-sent events, ported in sse_test.go) and the GraphQL tests whose
// handlers or servers execute queries against a schema with graphql-js.
func isPortable(test string) bool {
	for _, s := range []string{"subscription", "/websocket/", "/sse/", "setup-worker", ".browser.", "worker-",
		"graphql/compatibility.", "graphql/extensions.node.", "graphql/batched-queries.batched-execute.", "graphql/response-patching."} {
		if strings.Contains(test, s) {
			return false
		}
	}
	return true
}
