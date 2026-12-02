package o2p

import (
	"regexp"
	"sort"
	"strings"

	"mock/internal/js"
	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// generateCollectionFromOpenAPI.js, generateAuthForCollectionFromOpenAPI.js and the URL
// helpers.

var pathVarRe = regexp.MustCompile(`\{[^/{}]+\}`)

// fixPathVariablesInUrl replaces {text} with {{text}} (but not inside {{...}}).
func fixPathVariablesInUrl(url any) string {
	s, ok := url.(string)
	if !ok {
		return ""
	}
	u := js.S(s)
	var out strings.Builder
	last := 0
	for _, loc := range pathVarRe.FindAllStringIndex(s, -1) {
		// offsets in UTF-16 units for the replacer's checks
		start := len(js.S(s[:loc[0]]))
		matchLen := len(js.S(s[loc[0]:loc[1]]))
		out.WriteString(s[last:loc[0]])
		match := s[loc[0]:loc[1]]
		prevBrace := start > 0 && u[start-1] == '{'
		nextIdx := start + matchLen + 1
		nextIsBrace := nextIdx < len(u) && u[nextIdx] == '}'
		if prevBrace && !nextIsBrace {
			out.WriteString(match)
		} else {
			out.WriteString("{" + match + "}")
		}
		last = loc[1]
	}
	out.WriteString(s[last:])
	return out.String()
}

var trailingSlashes = regexp.MustCompile(`/+$`)

// getServerKey is schemaUtils.getServerKey.
func getServerKey(server any) string {
	url := trailingSlashes.ReplaceAllString(fixPathVariablesInUrl(jsrt.Prop(server, "url")), "")
	type pair struct{ name, def string }
	var defaults []pair
	vars := jsrt.Prop(server, "variables")
	for _, name := range jsrt.Keys(vars) {
		v := jsrt.Prop(vars, name)
		d := jsrt.Prop(v, "default")
		ds := ""
		if jsrt.Truthy(d) {
			ds = jsrt.ToString(d)
		}
		defaults = append(defaults, pair{name, ds})
	}
	sort.SliceStable(defaults, func(i, j int) bool { return jsrt.CompareUnits(defaults[i].name, defaults[j].name) < 0 })
	list := []any{}
	for _, d := range defaults {
		list = append(list, []any{d.name, d.def})
	}
	s, _ := jsonv.Stringify([]any{url, list})
	return s
}

func getCollectionName(title any) any {
	if jsrt.IsEmpty(title) {
		return "Imported from OpenAPI"
	}
	if _, ok := title.(string); !ok {
		return "Imported from OpenAPI"
	}
	return title
}

func collectionDescription(openapi *jsonv.Object) any {
	description := jsrt.GetOr(openapi, "info.description", "")
	if contact := jsrt.Get(openapi, "info.contact"); jsrt.Truthy(contact) {
		var parts []string
		if n := jsrt.Prop(contact, "name"); jsrt.Truthy(n) {
			parts = append(parts, " Name: "+jsrt.ToString(n))
		}
		if e := jsrt.Prop(contact, "email"); jsrt.Truthy(e) {
			parts = append(parts, " Email: "+jsrt.ToString(e))
		}
		if len(parts) > 0 {
			d := description
			if !jsrt.StrictEqual(d, "") {
				d = jsAddAny(d, "\n\n")
			}
			description = jsAddAny(d, "Contact Support:\n"+strings.Join(parts, "\n"))
		}
	}
	return description
}

// jsAddAny is a + b where b is a string.
func jsAddAny(a any, b string) any {
	return jsrt.ToString(a) + b
}

var pathItemMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace", "connect"}

func addUniqueServers(target *[]any, servers any, seen map[string]bool) {
	for _, server := range iterValues(servers) {
		if !jsrt.Truthy(server) {
			continue
		}
		if _, ok := jsrt.Prop(server, "url").(string); !ok {
			continue
		}
		key := getServerKey(server)
		if !seen[key] {
			seen[key] = true
			*target = append(*target, server)
		}
	}
}

func (ctx *context) visitPathItemServers(pathItem any, target *[]any, seen map[string]bool) {
	if ref := jsrt.Prop(pathItem, "$ref"); jsrt.Truthy(ref) {
		pathItem = ctx.resolveRefFromSchema(jsrt.ToString(ref), 0, nil)
	}
	if !jsrt.Truthy(pathItem) || !jsrt.IsObject(pathItem) {
		return
	}
	addUniqueServers(target, jsrt.Prop(pathItem, "servers"), seen)
	for _, op := range pathItemOperations(pathItem, pathItemMethods, isOpenAPI32(ctx.openapi)) {
		addUniqueServers(target, jsrt.Prop(op.op, "servers"), seen)
	}
}

type serverEntry struct {
	key       string
	variables []any
}

var baseURLVarRe = regexp.MustCompile(`^baseUrl(\d+)?$`)

// collectionData is generateCollectionFromOpenAPI(context): the collection definition and
// its variables.
func (ctx *context) collectionData() (*jsonv.Object, []any) {
	openapi := ctx.openapi
	if jsrt.IsEmpty(openapi.Value("servers")) {
		s := jsonv.NewObject()
		s.Set("url", "/")
		openapi.Set("servers", []any{s})
	}
	openapi.Set("securityDefs", jsrt.GetOr(openapi, "components.securitySchemes", jsonv.NewObject()))
	openapi.Set("baseUrlVariables", jsrt.Get(openapi, "servers.0.variables"))
	openapi.Set("baseUrl", fixPathVariablesInUrl(jsrt.GetOr(openapi, "servers.0.url", "{{baseURL}}")))

	var servers []any
	seen := map[string]bool{}
	addUniqueServers(&servers, openapi.Value("servers"), seen)
	for _, p := range iterValues(openapi.Value("paths")) {
		ctx.visitPathItemServers(p, &servers, seen)
	}
	for _, p := range iterValues(openapi.Value("webhooks")) {
		ctx.visitPathItemServers(p, &servers, seen)
	}

	var collectionVariables []any
	registry := map[string]serverEntry{}
	defaults := map[string]string{}
	for index, server := range servers {
		key := "baseUrl"
		if index > 0 {
			key = "baseUrl" + itoa(index)
		}
		var variables []any
		value := trailingSlashes.ReplaceAllString(fixPathVariablesInUrl(jsrt.Prop(server, "url")), "")
		if index == 0 && value == "" {
			value = fixPathVariablesInUrl(jsrt.Prop(server, "url"))
		}
		vars := jsrt.Prop(server, "variables")
		for _, name := range jsrt.Keys(vars) {
			v := jsrt.Prop(vars, name)
			def := jsrt.Prop(v, "default")
			var defaultValue any = ""
			if jsrt.Truthy(def) {
				defaultValue = def
			}
			baseKey := name
			if baseURLVarRe.MatchString(name) {
				baseKey = name + "Variable"
			}
			variableKey := baseKey
			suffix := 0
			defStr, _ := jsonv.Stringify(defaultValue)
			for {
				d, ok := defaults[variableKey]
				if !ok || d == defStr {
					break
				}
				suffix++
				variableKey = baseKey + itoa(suffix)
			}
			if _, ok := defaults[variableKey]; !ok {
				defaults[variableKey] = defStr
				collectionVariables = append(collectionVariables, kv(variableKey, defaultValue))
			}
			if variableKey != name {
				value = strings.Join(strings.Split(value, "{{"+name+"}}"), "{{"+variableKey+"}}")
			}
			variables = append(variables, kv(variableKey, defaultValue))
		}
		registry[getServerKey(server)] = serverEntry{key: key, variables: variables}
		collectionVariables = append(collectionVariables, kv(key, value))
	}
	ctx.serverRegistry = registry

	info := jsonv.NewObject()
	info.Set("name", getCollectionName(jsrt.Get(openapi, "info.title")))
	info.Set("description", collectionDescription(openapi))
	data := jsonv.NewObject()
	data.Set("info", info)
	if auth := ctx.authHelper(openapi.Value("security")); auth != nil {
		data.Set("auth", auth)
	} else {
		data.Set("auth", nil)
	}
	return data, collectionVariables
}

func kv(key string, value any) *jsonv.Object {
	o := jsonv.NewObject()
	o.Set("key", key)
	o.Set("value", value)
	return o
}

var flowTypes = map[string]string{
	"authorizationCode":   "authorization_code",
	"implicit":            "implicit",
	"password":            "password_credentials",
	"clientCredentials":   "client_credentials",
	"deviceAuthorization": "device_authorization",
}

func helperParams(pairs ...any) []any {
	var out []any
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, kv(pairs[i].(string), pairs[i+1]))
	}
	return out
}

// authHelper is generateAuthForCollectionFromOpenAPI(openapi, securitySet): nil for no
// auth (null).
func (ctx *context) authHelper(securitySet any) *jsonv.Object {
	if !jsrt.Truthy(securitySet) {
		return nil
	}
	if arr, ok := securitySet.([]any); ok && len(arr) == 0 {
		return nil
	}
	var helper *jsonv.Object
	securityDefs := ctx.openapi.Value("securityDefs")
	for _, security := range iterValues(securitySet) {
		if jsrt.IsObject(security) && jsrt.IsEmpty(security) {
			helper = jsonv.NewObject()
			helper.Set("type", "noauth")
			break
		}
		keys := jsrt.Keys(security)
		var def any
		if len(keys) > 0 {
			def = jsrt.Prop(securityDefs, keys[0])
		} else {
			def = jsrt.Prop(securityDefs, "undefined")
		}
		if !jsrt.IsObject(def) {
			continue
		}
		typ := jsrt.Prop(def, "type")
		scheme := jsrt.ToLower(jsrt.Prop(def, "scheme"))
		switch {
		case typ == "http":
			switch scheme {
			case "basic":
				helper = authObject("basic", helperParams("username", "{{basicAuthUsername}}", "password", "{{basicAuthPassword}}"))
			case "bearer":
				helper = authObject("bearer", helperParams("token", "{{bearerToken}}"))
			case "digest":
				helper = authObject("digest", helperParams("username", "{{digestAuthUsername}}", "password", "{{digestAuthPassword}}", "realm", "{{realm}}"))
			case "oauth", "oauth1":
				helper = authObject("oauth1", helperParams("consumerSecret", "{{consumerSecret}}", "consumerKey", "{{consumerKey}}", "addParamsToHeader", true))
			}
		case typ == "oauth2":
			params := []any{}
			flows := jsrt.Prop(def, "flows")
			var flowObj any
			current := ""
			if jsrt.IsObject(flows) {
				fk := jsrt.Keys(flows)
				first := "undefined"
				if len(fk) > 0 {
					first = fk[0]
				}
				if t, ok := flowTypes[first]; ok {
					current = t
					flowObj = jsrt.Get(def, "flows."+first)
				}
			}
			if current != "" {
				if scopes := jsrt.Prop(flowObj, "scopes"); !jsrt.IsEmpty(scopes) {
					params = append(params, kv("scope", strings.Join(jsrt.Keys(scopes), " ")))
				}
				if r := jsrt.Prop(flowObj, "refreshUrl"); !jsrt.IsEmpty(r) {
					params = append(params, kv("redirect_uri", stringOr(r, "{{oAuth2CallbackURL}}")))
				}
				if current != "implicit" {
					if t := jsrt.Prop(flowObj, "tokenUrl"); !jsrt.IsEmpty(t) {
						params = append(params, kv("accessTokenUrl", stringOr(t, "{{oAuth2AccessTokenURL}}")))
					}
				}
				if current != "password_credentials" && current != "client_credentials" && current != "device_authorization" {
					if a := jsrt.Prop(flowObj, "authorizationUrl"); !jsrt.IsEmpty(a) {
						params = append(params, kv("authUrl", stringOr(a, "{{oAuth2AuthURL}}")))
					}
				}
				if current == "device_authorization" {
					if d := jsrt.Prop(flowObj, "deviceAuthorizationUrl"); !jsrt.IsEmpty(d) {
						params = append(params, kv("deviceAuthorizationUrl", stringOr(d, "{{oAuth2DeviceAuthorizationURL}}")))
					}
				}
				params = append(params, kv("grant_type", current))
			}
			helper = authObject("oauth2", params)
		case typ == "apiKey":
			name := stringOr(jsrt.Prop(def, "name"), "{{apiKeyName}}")
			in := jsrt.Prop(def, "in")
			if in != "query" && in != "header" {
				in = "header"
			}
			helper = authObject("apikey", helperParams("key", name, "value", "{{apiKey}}", "in", in))
		}
		if helper != nil && !jsrt.IsEmpty(helper) {
			break
		}
	}
	return helper
}

func stringOr(v any, def string) any {
	if _, ok := v.(string); ok {
		return v
	}
	return def
}

func authObject(typ string, params []any) *jsonv.Object {
	o := jsonv.NewObject()
	o.Set("type", typ)
	if params == nil {
		params = []any{}
	}
	o.Set(typ, params)
	return o
}
