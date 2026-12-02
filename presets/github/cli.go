package github

// The command line of @octokit/fixtures-server (bin/server.js), as `mock github`.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// FixturesServerVersion is the @octokit/fixtures-server release this package ports.
const FixturesServerVersion = "8.1.7"

// FixturesVersion is the @octokit/fixtures release of the bundled scenarios.
const FixturesVersion = "23.1.1"

// CLI runs octokit-fixtures-server's command line until ctx is done. The defaults come
// from PORT, FIXTURES_URL (or NOW_URL), LOG_LEVEL, TTL (milliseconds) and FIXTURES (a
// glob of nock fixture files; the bundled scenarios when empty).
func CLI(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fsys := flag.NewFlagSet("mock github", flag.ContinueOnError)
	fsys.SetOutput(stderr)
	port := fsys.Int("port", envInt("PORT", 3000), "port the server listens on")
	defURL := os.Getenv("NOW_URL")
	if defURL == "" {
		defURL = os.Getenv("FIXTURES_URL")
	}
	fixturesURL := fsys.String("fixtures-url", defURL, "address in the URLs of loaded fixtures (default http://localhost:<port>)")
	logLevel := fsys.String("log-level", envString("LOG_LEVEL", "info"), "logging level (debug shows loaded and completed fixtures)")
	ttl := fsys.Int("ttl", envInt("TTL", 60000), "expiration time for loaded fixtures in ms")
	glob := fsys.String("fixtures", os.Getenv("FIXTURES"), "glob path for JSON fixture files created by nock (default: the bundled scenarios)")
	if err := fsys.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	opts := Options{Port: *port, FixturesURL: *fixturesURL, TTL: time.Duration(*ttl) * time.Millisecond}
	if *glob != "" {
		fixtures, err := GlobFixtures(*glob)
		if err != nil {
			return err
		}
		opts.Fixtures = fixtures
	}
	switch strings.ToLower(*logLevel) {
	case "trace", "debug":
		opts.Logf = func(format string, args ...any) { fmt.Fprintf(stdout, format+"\n", args...) }
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(*port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: NewServer(opts), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(stdout, "🌐  http://localhost:%d\n", ln.Addr().(*net.TCPAddr).Port)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	_ = srv.Close()
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envString(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return def
}

// GlobFixtures reads the nock fixture files matching pattern ("**" matches any number of
// directories) by scenario name: the file's base name without ".json", or the directory's
// name for a normalized-fixture.json, as fixtures-server names them.
func GlobFixtures(pattern string) (map[string][]*Fixture, error) {
	pattern = path.Clean(filepath.ToSlash(pattern))
	root := "."
	if i := strings.IndexAny(pattern, "*?["); i >= 0 {
		if j := strings.LastIndex(pattern[:i], "/"); j >= 0 {
			root = pattern[:j]
			if root == "" {
				root = "/"
			}
		}
	} else {
		root = path.Dir(pattern)
	}
	out := map[string][]*Fixture{}
	err := filepath.WalkDir(filepath.FromSlash(root), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !globMatch(strings.Split(pattern, "/"), strings.Split(filepath.ToSlash(p), "/")) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		list, err := ParseFixtures(data)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		name := strings.TrimSuffix(filepath.Base(p), ".json")
		if filepath.Base(p) == "normalized-fixture.json" {
			name = filepath.Base(filepath.Dir(p))
		}
		out[name] = list
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// globMatch matches path segments against pattern segments, "**" matching any number.
func globMatch(pattern, name []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			for i := 0; i <= len(name); i++ {
				if globMatch(pattern[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(pattern[0], name[0]); !ok {
			return false
		}
		pattern, name = pattern[1:], name[1:]
	}
	return len(name) == 0
}
