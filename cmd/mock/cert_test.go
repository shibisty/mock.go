package main

import (
	"bufio"
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"mock/internal/certinfo"
)

type certStep struct {
	Run    []string                `json:"run"`
	Shell  string                  `json:"shell"`
	Code   int                     `json:"code"`
	Stdout string                  `json:"stdout"`
	Stderr string                  `json:"stderr"`
	Files  map[string]recordedFile `json:"files"`
}

type recordedFile struct {
	Mode    string            `json:"mode"`
	Summary *certinfo.Summary `json:"summary"`
}

type certScenario struct {
	Name  string            `json:"name"`
	Env   map[string]string `json:"env"`
	Steps []certStep        `json:"steps"`
}

var expiryDate = regexp.MustCompile(`It will expire on \d{1,2} [A-Z][a-z]+ \d{4}`)

// asMock is mkcert's text with its command line written as mock's.
func asMock(s string) string {
	r := strings.NewReplacer(
		"Usage of mkcert:", "Usage of mock cert:",
		"$ mkcert ", "$ mock cert ",
		`"mkcert -`, `"mock cert -`,
	)
	return r.Replace(s)
}

// runCertStep runs mock cert in-process the way main does: mkcert's fatal errors on standard
// error with their exit code.
func runCertStep(args []string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	err := certCommand(args, &out, &errOut)
	var fatal *certFatal
	switch {
	case err == nil:
	case errors.As(err, &fatal):
		if fatal.msg != "" {
			fmt.Fprintln(&errOut, fatal.msg)
		}
		code = fatal.exitCode()
	default:
		fmt.Fprintln(&errOut, err)
		code = 1
	}
	return code, out.String(), errOut.String()
}

func certFiles(t *testing.T, tmp string) map[string]recordedFile {
	t.Helper()
	var ca *x509.Certificate
	if data, err := os.ReadFile(filepath.Join(tmp, "caroot", "rootCA.pem")); err == nil {
		if b, _ := pem.Decode(data); b != nil {
			ca, _ = x509.ParseCertificate(b.Bytes)
		}
	}
	out := map[string]recordedFile{}
	_ = filepath.WalkDir(tmp, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(tmp, p)
		top := strings.Split(filepath.ToSlash(rel), "/")[0]
		if d.IsDir() {
			if top == "home" || top == "bin" || top == "java" {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			// 0400 files are readable by their owner; anything else is a test bug.
			t.Fatal(err)
		}
		s := certinfo.Describe(data, ca)
		out[filepath.ToSlash(rel)] = recordedFile{Mode: fmt.Sprintf("0o%o", info.Mode().Perm()), Summary: &s}
		return nil
	})
	return out
}

// sameSummary compares summaries; validity periods may differ by a couple of days (months
// and leap years: mkcert counts calendar years and months from today).
func sameSummary(a, b *certinfo.Summary) bool {
	if a == nil || b == nil {
		return a == b
	}
	if len(a.Blocks) != len(b.Blocks) || a.Error != b.Error {
		return false
	}
	for i := range a.Blocks {
		x, y := a.Blocks[i], b.Blocks[i]
		d := x.ValidityDays - y.ValidityDays
		if d < -2 || d > 2 {
			return false
		}
		x.ValidityDays, y.ValidityDays = 0, 0
		if !reflect.DeepEqual(x, y) {
			return false
		}
	}
	return true
}

func keys(m map[string]recordedFile) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestMkcertRecordings runs mock cert in the scenarios mkcert v1.4.4 was recorded in
// (scripts/fixtures/mkcert): the same output, exit codes, files, modes and certificates.
func TestMkcertRecordings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the scenarios use bash and POSIX file modes")
	}
	f, err := os.Open("../../testdata/mkcert/mkcert.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var scenarios []certScenario
	if data, err := os.ReadFile("../../testdata/mkcert/scenarios.json"); err != nil {
		t.Fatal(err)
	} else if err := json.Unmarshal(data, &scenarios); err != nil {
		t.Fatal(err)
	}
	envOf := map[string]map[string]string{}
	for _, s := range scenarios {
		envOf[s.Name] = s.Env
	}
	realPath := os.Getenv("PATH")
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	wd, _ := os.Getwd()
	defer func() { _ = os.Chdir(wd) }()

	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<22)
	count := 0
	for sc.Scan() {
		var rec certScenario
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		count++
		t.Run(rec.Name, func(t *testing.T) {
			tmp := t.TempDir()
			for _, d := range []string{"home", "bin"} {
				if err := os.Mkdir(filepath.Join(tmp, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			env := map[string]string{
				"CAROOT":       filepath.Join(tmp, "caroot"),
				"HOME":         filepath.Join(tmp, "home"),
				"PATH":         filepath.Join(tmp, "bin"),
				"TRUST_STORES": "system",
				"LANG":         "C",
			}
			for k, v := range envOf[rec.Name] {
				env[k] = strings.ReplaceAll(v, "$TMP", tmp)
			}
			for k, v := range env {
				t.Setenv(k, v)
			}
			if _, ok := envOf[rec.Name]["JAVA_HOME"]; !ok {
				t.Setenv("JAVA_HOME", "")
			}
			if err := os.Chdir(tmp); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chdir(wd) }()
			for i, step := range rec.Steps {
				if step.Shell != "" {
					cmd := exec.Command(bash, "-c", step.Shell)
					cmd.Dir = tmp
					cmd.Env = append(os.Environ(), "PATH="+realPath, "TMP="+tmp)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("step %d: %s: %v\n%s", i, step.Shell, err, out)
					}
					continue
				}
				code, stdout, stderr := runCertStep(step.Run)
				norm := func(s string) string {
					s = strings.ReplaceAll(s, tmp, "$TMP")
					return expiryDate.ReplaceAllString(s, "It will expire on <date>")
				}
				stdout, stderr = norm(stdout), norm(stderr)
				if code != step.Code {
					t.Errorf("step %d %q: exit code %d, want %d\nstderr: %s", i, step.Run, code, step.Code, stderr)
				}
				if want := asMock(step.Stdout); stdout != want {
					t.Errorf("step %d %q: stdout\n%s\nwant\n%s", i, step.Run, stdout, want)
				}
				if want := asMock(step.Stderr); stderr != want {
					t.Errorf("step %d %q: stderr\n%s\nwant\n%s", i, step.Run, stderr, want)
				}
				got := certFiles(t, tmp)
				if !reflect.DeepEqual(keys(got), keys(step.Files)) {
					t.Fatalf("step %d %q: files %v, want %v", i, step.Run, keys(got), keys(step.Files))
				}
				for name, want := range step.Files {
					g := got[name]
					if g.Mode != want.Mode {
						t.Errorf("step %d: %s: mode %s, want %s", i, name, g.Mode, want.Mode)
					}
					if !sameSummary(g.Summary, want.Summary) {
						gj, _ := json.MarshalIndent(g.Summary, "", " ")
						wj, _ := json.MarshalIndent(want.Summary, "", " ")
						t.Errorf("step %d: %s:\n%s\nwant\n%s", i, name, gj, wj)
					}
				}
			}
		})
	}
	if count != len(scenarios) {
		t.Fatalf("%d recordings for %d scenarios", count, len(scenarios))
	}
}
