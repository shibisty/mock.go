package openapi

import (
	"errors"
	"regexp"
	"sort"
	"strings"

	"mock/internal/js"
)

type matchType int

const (
	noMatch matchType = iota
	matchConcrete
	matchTemplated
)

var templatedRe = regexp.MustCompile(`\{(.+)\}`)

func isTemplated(fragment string) bool { return templatedRe.MatchString(fragment) }

// matchScore is the router's calculateMatchScore.
func matchScore(endpoint, request string) float64 {
	ep := strings.Split(endpoint, "/")
	rp := strings.Split(request, "/")
	score := 0.0
	for i := range ep {
		if i < len(rp) && ep[i] == rp[i] {
			score++
		} else if isTemplated(ep[i]) {
			score += 0.5
		} else {
			break
		}
	}
	return score
}

func decodePathFragment(f string) string {
	if f == "" {
		return f
	}
	d, err := js.DecodeURIComponent(js.S(f))
	if err != nil {
		return f
	}
	return d.String()
}

func fragmentize(path string) ([]string, error) {
	if path == "" || !strings.HasPrefix(path, "/") {
		return nil, errors.New("Malformed path '" + path + "'")
	}
	parts := strings.Split(path, "/")[1:]
	for i, p := range parts {
		parts[i] = decodePathFragment(p)
	}
	return parts, nil
}

var templateVarRe = regexp.MustCompile(`\\\{[^\\]+\\\}`)

// matchPath is the router's matchPath.
func matchPath(requestPath, operationPath string) (matchType, error) {
	opFrags, err := fragmentize(operationPath)
	if err != nil {
		return noMatch, err
	}
	reqFrags, err := fragmentize(requestPath)
	if err != nil {
		return noMatch, err
	}
	if len(opFrags) != len(reqFrags) {
		return noMatch, nil
	}
	templated := false
	for i, rf := range reqFrags {
		of := opFrags[i]
		if !isTemplated(of) {
			if of == rf {
				continue
			}
			return noMatch, nil
		}
		escaped := regexp.QuoteMeta(of)
		// QuoteMeta escapes { and } the same way escapeRegExp does.
		capture := templateVarRe.ReplaceAllString(escaped, "(.*)")
		re, err := regexp.Compile(capture)
		if err != nil {
			return noMatch, err
		}
		if !re.MatchString(rf) {
			return noMatch, nil
		}
		templated = true
	}
	if templated {
		return matchTemplated, nil
	}
	return matchConcrete, nil
}

var serverVarRe = regexp.MustCompile(`\{(.*?)\}`)

// matchBaseURL is the router's matchBaseUrl.
func matchBaseURL(server *Server, baseURL string) (matchType, error) {
	var convErr error
	groups := 0
	pattern := serverVarRe.ReplaceAllStringFunc(server.URL, func(m string) string {
		name := m[1 : len(m)-1]
		v, ok := server.Variables[name]
		if !ok {
			if convErr == nil {
				convErr = errors.New("Variable '" + name + "' is not defined, cannot parse input.")
			}
			return m
		}
		groups++
		if len(v.Enum) > 0 {
			enums := append([]string(nil), v.Enum...)
			sort.SliceStable(enums, func(i, j int) bool { return len(enums[i]) > len(enums[j]) })
			return "(" + strings.Join(enums, "|") + ")"
		}
		return "(.*?)"
	})
	if convErr != nil {
		return noMatch, convErr
	}
	if server.Variables == nil {
		pattern = server.URL
		groups = 0
	}
	re, err := regexp.Compile("^" + pattern + "$")
	if err != nil {
		return noMatch, err
	}
	m := re.FindStringSubmatch(baseURL)
	if m == nil {
		return noMatch, nil
	}
	if len(m) > 1 {
		return matchTemplated, nil
	}
	return matchConcrete, nil
}

type routeMatch struct {
	path, method matchType
	server       matchType
	hasServer    bool
	op           *Operation
}

// route is prism-http's router.
func route(ops []*Operation, method, path, baseURL string) (*Operation, error) {
	sorted := append([]*Operation(nil), ops...)
	// A.sort(ord by score) then reverse: highest score first, ties in reverse order.
	sort.SliceStable(sorted, func(i, j int) bool { return matchScore(sorted[i].Path, path) < matchScore(sorted[j].Path, path) })
	for i, j := 0, len(sorted)-1; i < j; i, j = i+1, j-1 {
		sorted[i], sorted[j] = sorted[j], sorted[i]
	}
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("The request path '" + path + "' must start with a slash.")
	}
	if len(sorted) == 0 {
		return nil, problem(tplNoResourceProvided, "The current document does not have any resource to match with.")
	}
	var matches []routeMatch
	for _, op := range sorted {
		pm, err := matchPath(path, op.Path)
		if err != nil {
			return nil, err
		}
		m := routeMatch{path: pm, op: op}
		if pm != noMatch && strings.EqualFold(op.Method, method) {
			m.method = matchConcrete
			if baseURL != "" && len(op.Servers) > 0 {
				sm, err := matchServer(op.Servers, baseURL)
				if err != nil {
					return nil, err
				}
				m.server, m.hasServer = sm, true
			}
		}
		matches = append(matches, m)
	}
	var pathMatches, methodMatches []routeMatch
	for _, m := range matches {
		if m.path != noMatch {
			pathMatches = append(pathMatches, m)
			if m.method != noMatch {
				methodMatches = append(methodMatches, m)
			}
		}
	}
	if len(pathMatches) == 0 {
		return nil, problem(tplNoPathMatched, "The route "+path+" hasn't been found in the specification file")
	}
	if len(methodMatches) == 0 {
		return nil, problem(tplNoMethodMatched, "The route "+path+" has been matched, but it does not have \""+method+"\" method defined")
	}
	if baseURL != "" {
		anyServers := false
		for _, op := range sorted {
			if len(op.Servers) > 0 {
				anyServers = true
			}
		}
		if !anyServers {
			return nil, problem(tplNoServerConfigGiven, "No server configuration has been provided, although "+baseURL+" is set as server url")
		}
		var serverMatches []routeMatch
		for _, m := range methodMatches {
			if m.hasServer && m.server != noMatch {
				serverMatches = append(serverMatches, m)
			}
		}
		if len(serverMatches) == 0 {
			return nil, problem(tplNoServerMatched, "The server url "+baseURL+" hasn't been matched with any of the provided servers")
		}
		return disambiguate(serverMatches), nil
	}
	return disambiguate(methodMatches), nil
}

func matchServer(servers []*Server, baseURL string) (matchType, error) {
	var found []matchType
	for _, s := range servers {
		m, err := matchBaseURL(s, baseURL)
		if err != nil {
			return noMatch, err
		}
		if m != noMatch {
			found = append(found, m)
		}
	}
	for _, m := range found {
		if m == matchConcrete {
			return m, nil
		}
	}
	if len(found) > 0 {
		return found[0], nil
	}
	return noMatch, nil
}

func disambiguate(matches []routeMatch) *Operation {
	is := func(m routeMatch, server, path matchType) bool {
		if !m.hasServer {
			return m.path == path
		}
		return m.server == server && m.path == path
	}
	for _, combo := range [][2]matchType{{matchConcrete, matchConcrete}, {matchTemplated, matchConcrete}, {matchConcrete, matchTemplated}} {
		for _, m := range matches {
			if is(m, combo[0], combo[1]) {
				return m.op
			}
		}
	}
	return matches[0].op
}
