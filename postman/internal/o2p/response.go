package o2p

import (
	"regexp"
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
	"mock/postman/internal/sdk"
)

type resolvedResponse struct {
	requestBody   any
	body          any
	contentHeader []any
	name          any
	exampleKey    any
	hasExampleKey bool
	bodyType      string
	acceptHeader  []any
}

// resolveResponseBody is resolveResponseBody(context, responseBody, requestBodyExamples,
// code, parameterExampleKeys).
func (ctx *context) resolveResponseBody(responseBody any, requestExamples []namedExample, code any, paramKeys []string) []resolvedResponse {
	empty := []resolvedResponse{{body: jsrt.Undefined, requestBody: jsrt.Undefined, bodyType: "\x00"}}
	if jsrt.IsEmpty(responseBody) {
		return empty
	}
	if jsrt.Truthy(jsrt.Prop(responseBody, "$ref")) {
		responseBody = ctx.resolveSchema(responseBody, true)
	}
	content := jsrt.Prop(responseBody, "content")
	if jsrt.IsEmpty(content) {
		return empty
	}
	bodyType := rawBodyType(content)
	family := headerFamily(bodyType)
	mediaType := jsrt.Prop(content, bodyType)
	responseMediaType := mediaType
	usingItemSchema := false
	if isOpenAPI32(ctx.openapi) && jsrt.IsObject(mediaType) && jsrt.IsObject(jsrt.Prop(mediaType, "itemSchema")) {
		o := jsonv.NewObject()
		if mo, ok := mediaType.(*jsonv.Object); ok {
			o.Assign(mo)
		}
		o.Set("schema", jsrt.Prop(mediaType, "itemSchema"))
		responseMediaType = o
		usingItemSchema = !(ctx.opts.ParametersResolution == "example" &&
			(!jsrt.IsUndef(jsrt.Prop(mediaType, "example")) || !jsrt.IsEmpty(jsrt.Prop(mediaType, "examples"))))
	}
	res := ctx.resolveBodyData(responseMediaType, bodyType, true, code, requestExamples, paramKeys)
	var out []resolvedResponse
	for _, bd := range res.generated {
		var reqData any = jsrt.Undefined
		if bd.hasRequest {
			reqData = bd.request
		}
		respData := bd.response
		if bodyType == textXML || bodyType == appXML || family == headerXML {
			if jsrt.Truthy(respData) {
				respData = xmlVersionContent(respData)
			}
		}
		indent := ctx.opts.IndentCharacter
		requestRaw := serialiseGeneratedBody(reqData, indent)
		responseRaw := serialiseGeneratedBody(respData, indent)
		mediaTypes := jsrt.Keys(content)
		bt := bodyType
		if usingItemSchema && jsrt.Truthy(responseRaw) {
			responseRaw, bt = wrapStreamingItemBody(bodyType, respData, responseRaw)
			bodyType = bt
		}
		var accept []any
		if len(mediaTypes) > 0 {
			accept = []any{kv("Accept", mediaTypes[0])}
		}
		out = append(out, resolvedResponse{
			requestBody:   requestRaw,
			body:          responseRaw,
			contentHeader: []any{kv("Content-Type", bt)},
			name:          bd.name,
			exampleKey:    bd.exampleKey,
			hasExampleKey: bd.hasExampleKey,
			bodyType:      bt,
			acceptHeader:  accept,
		})
	}
	return out
}

// wrapStreamingItemBody frames one faked body as a chunk of an OAS 3.2 stream.
func wrapStreamingItemBody(bodyType string, data any, raw any) (any, string) {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(bodyType, ";", 2)[0]))
	compactJSON, ok := jsonv.Stringify(data)
	if !ok {
		compactJSON = "null"
	}
	switch mediaType {
	case "application/jsonl", "application/x-ndjson", "application/ndjson":
		return compactJSON + "\n", bodyType
	case "application/json-seq":
		return "\x1e" + compactJSON + "\n", bodyType
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := "postman-openapi-stream"
		contentType := bodyType + "; boundary=" + boundary
		if m := boundaryRe.FindStringSubmatch(bodyType); m != nil {
			boundary = m[1]
			contentType = bodyType
		}
		disp := ""
		if mediaType == "multipart/form-data" {
			disp = "Content-Disposition: form-data; name=\"item\"\r\n"
		}
		return "--" + boundary + "\r\n" + disp + "Content-Type: application/json\r\n\r\n" + compactJSON + "\r\n--" + boundary + "--\r\n", contentType
	}
	if mediaType != "text/event-stream" {
		return raw, bodyType
	}
	return formatServerSentEvent(data), bodyType
}

var boundaryRe = regexp.MustCompile(`(?i)(?:^|;)\s*boundary="?([^";]+)"?`)

var newlineRe = regexp.MustCompile(`[\r\n]`)
var lineSplitRe = regexp.MustCompile(`\r\n|\r|\n`)

func formatServerSentEvent(value any) string {
	fields, ok := value.(*jsonv.Object)
	if !ok {
		fields = jsonv.NewObject()
		fields.Set("data", value)
	}
	var lines []string
	data := fields.Value("data")
	if v := fields.Value("event"); !jsrt.IsUndef(v) {
		lines = append(lines, "event: "+newlineRe.ReplaceAllString(jsrt.ToString(v), " "))
	}
	if v := fields.Value("id"); !jsrt.IsUndef(v) && !strings.Contains(jsrt.ToString(v), "\x00") {
		lines = append(lines, "id: "+newlineRe.ReplaceAllString(jsrt.ToString(v), " "))
	}
	if v := fields.Value("retry"); !jsrt.IsUndef(v) {
		n := jsrt.ToNumber(v)
		if n == float64(int64(n)) && n >= 0 {
			lines = append(lines, "retry: "+jsrt.ToString(v))
		}
	}
	if jsrt.IsUndef(data) {
		payload := jsonv.NewObject()
		for _, k := range fields.Keys() {
			switch k {
			case "event", "id", "retry", "data":
				continue
			}
			payload.Set(k, fields.Value(k))
		}
		if payload.Len() > 0 || len(lines) == 0 {
			if payload.Len() == 0 {
				data = fields
			} else {
				data = payload
			}
		}
	}
	if !jsrt.IsUndef(data) {
		var s string
		if jsrt.IsObject(data) {
			s, _ = jsonv.Stringify(data)
		} else {
			s = jsrt.ToString(data)
		}
		for _, line := range lineSplitRe.Split(s, -1) {
			lines = append(lines, "data: "+line)
		}
	}
	return strings.Join(lines, "\n") + "\n\n"
}

// resolveResponseHeaders is resolveResponseHeaders(context, responseHeaders).
func (ctx *context) resolveResponseHeaders(responseHeaders any) []any {
	headers := []any{}
	if jsrt.Has(responseHeaders, "$ref") {
		responseHeaders = ctx.resolveSchema(responseHeaders, true)
	}
	for _, name := range jsrt.Keys(responseHeaders) {
		value := jsrt.Prop(responseHeaders, name)
		if jsrt.Has(value, "$ref") {
			value = ctx.resolveSchema(value, true)
		}
		if !jsrt.IsObject(value) {
			continue
		}
		if !ctx.opts.IncludeDeprecated && jsrt.Truthy(jsrt.Prop(value, "deprecated")) {
			continue
		}
		headerValue := ctx.resolveValueOfParameter(value, false, true, nil)
		switch v := headerValue.(type) {
		case float64:
			headerValue = jsonv.NumberString(v)
		case bool:
			headerValue = jsrt.ToString(v)
		}
		data := jsonv.NewObject()
		if vo, ok := value.(*jsonv.Object); ok {
			data.Assign(vo)
		}
		data.Set("name", name)
		headers = append(headers, ctx.serialiseParams(data, headerValue, true)...)
		if jsrt.Truthy(data.Value("schema")) {
			schema := data.Value("schema")
			if jsrt.Has(schema, "$ref") || jsrt.Has(schema, "anyOf") || jsrt.Has(schema, "oneOf") || jsrt.Has(schema, "allOf") {
				ctx.resolveSchema(schema, false)
			}
		}
	}
	return headers
}

func previewLanguage(bodyType string) string {
	switch headerFamily(bodyType) {
	case headerJSON:
		return "json"
	case headerXML:
		return "xml"
	}
	return "text"
}

// responseAuthHelper is getResponseAuthHelper(requestAuthHelper): query and header params.
func responseAuthHelper(auth any) (query, header []any) {
	query, header = []any{}, []any{}
	if !jsrt.IsObject(auth) {
		return
	}
	typ := jsrt.Prop(auth, "type")
	desc := "Added as a part of security scheme: " + jsrt.ToString(typ)
	param := func(key, value any) *jsonv.Object {
		o := jsonv.NewObject()
		o.Set("key", key)
		o.Set("value", value)
		o.Set("description", desc)
		return o
	}
	find := func(params any, key string) any {
		for _, p := range iterValues(params) {
			if jsrt.Prop(p, "key") == key {
				return jsrt.Prop(p, "value")
			}
		}
		jsrt.Throw("TypeError", "Cannot read properties of undefined (reading 'value')")
		return nil
	}
	switch typ {
	case "apikey":
		loc := find(jsrt.Prop(auth, "apikey"), "in")
		p := param(find(jsrt.Prop(auth, "apikey"), "key"), "<API Key>")
		switch loc {
		case "query":
			query = append(query, p)
		case "header":
			header = append(header, p)
		default:
			jsrt.Throw("TypeError", "Cannot read properties of undefined (reading 'push')")
		}
	case "basic":
		header = append(header, param("Authorization", "Basic <credentials>"))
	case "bearer":
		header = append(header, param("Authorization", "Bearer <token>"))
	case "digest":
		header = append(header, param("Authorization", "Digest <credentials>"))
	case "oauth1":
		header = append(header, param("Authorization", "OAuth <credentials>"))
	case "oauth2":
		header = append(header, param("Authorization", "<token>"))
	}
	return
}

type keyedParams struct {
	queryParams []any
	headers     []any
	pathParams  []any
}

// resolveResponses is resolveResponseForPostmanRequest(context, operationItem, request,
// paramExamples): the saved responses and the request's Accept header.
func (ctx *context) resolveResponses(operation any, request *jsonv.Object, paramKeys []string, forKey func(string) keyedParams) ([]any, []any) {
	var responses []any
	var requestAccept []any
	var requestExamples []namedExample
	requestBody := jsrt.Prop(operation, "requestBody")
	if jsrt.TypeOf(requestBody) == "object" && requestBody != nil {
		if jsrt.Truthy(jsrt.Prop(requestBody, "$ref")) {
			requestBody = ctx.resolveSchema(requestBody, true)
		}
		content := jsrt.Prop(requestBody, "content")
		if jsrt.TypeOf(content) == "object" && content != nil {
			rbt := rawBodyType(content)
			isXML := rbt == appXML || rbt == textXML || headerFamily(rbt) == headerXML
			for _, ct := range jsrt.Keys(content) {
				c := jsrt.Prop(content, ct)
				if !jsrt.Has(c, "examples") {
					continue
				}
				examples := jsrt.Prop(c, "examples")
				for _, name := range jsrt.Keys(examples) {
					example := jsrt.Prop(examples, name)
					if isXML && jsrt.Truthy(prop(example, "value")) {
						data := ctx.getExampleData(exampleObj(name, example))
						body := ctx.xmlExampleData(data, ctx.resolveSchema(jsrt.Prop(c, "schema"), true))
						if eo, ok := example.(*jsonv.Object); ok {
							eo.Set("value", xmlVersionContent(body))
						}
					}
					requestExamples = append(requestExamples, namedExample{key: name, value: example, contentType: ct})
				}
			}
		}
	}
	responsesObj := jsrt.Prop(operation, "responses")
	for _, code := range jsrt.Keys(responsesObj) {
		responseObj := jsrt.Prop(responsesObj, code)
		responseSchema := responseObj
		if jsrt.Has(responseObj, "$ref") {
			responseSchema = ctx.resolveSchema(responseObj, true)
		}
		auth := request.Value("auth")
		resolved := ctx.resolveResponseBody(responseSchema, requestExamples, code, paramKeys)
		headers := ctx.resolveResponseHeaders(prop(responseSchema, "headers"))
		codeStr := regexp.MustCompile(`X|x`).ReplaceAllString(code, "0")
		var codeV any
		if codeStr == "default" {
			codeV = jsrt.Undefined
		} else {
			codeV = jsrt.ToSafeInteger(codeStr)
		}
		for _, re := range resolved {
			var keyed *keyedParams
			if re.hasExampleKey && jsrt.Truthy(re.exampleKey) && forKey != nil {
				k := forKey(jsrt.ToString(re.exampleKey))
				keyed = &k
			}
			var baseHeaders any = request.Value("headers")
			var basePath any = jsrt.GetOr(request, "params.pathParams", []any{})
			var queryV any = jsrt.GetOr(request, "params.queryParams", []any{})
			if keyed != nil {
				baseHeaders, basePath, queryV = keyed.headers, keyed.pathParams, keyed.queryParams
			}
			reqHeaders, _ := jsrt.Clone(baseHeaders).([]any)
			if reqHeaders == nil {
				reqHeaders = []any{}
			}
			reqQuery, _ := jsrt.Clone(queryV).([]any)
			if reqQuery == nil {
				reqQuery = []any{}
			}
			if re.acceptHeader != nil {
				reqHeaders = append(reqHeaders, re.acceptHeader...)
			}
			var bodyOverride *jsonv.Object
			if jsrt.Get(request, "body.mode") == "raw" && !jsrt.IsNil(re.requestBody) {
				b := jsonv.NewObject()
				if bo, ok := request.Value("body").(*jsonv.Object); ok {
					b.Assign(bo)
				}
				b.Set("raw", re.requestBody)
				bodyOverride = b
			}
			if ctx.opts.IncludeAuthInfoInExample {
				if !jsrt.Truthy(auth) {
					if h := ctx.authHelper(ctx.openapi.Value("security")); h != nil {
						auth = h
					} else {
						auth = nil
					}
				}
				q, h := responseAuthHelper(auth)
				reqHeaders = append(reqHeaders, h...)
				reqQuery = append(reqQuery, q...)
			}
			original := jsonv.NewObject()
			original.Assign(request)
			original.Set("headers", reqHeaders)
			params := jsonv.NewObject()
			if po, ok := request.Value("params").(*jsonv.Object); ok {
				params.Assign(po)
			}
			params.Set("queryParams", reqQuery)
			params.Set("pathParams", basePath)
			original.Set("params", params)
			if bodyOverride != nil {
				original.Set("body", bodyOverride)
			}
			summary := jsrt.Get(responseSchema, "summary")
			summaryT := ""
			if s, ok := summary.(string); ok {
				summaryT = strings.TrimSpace(s)
			}
			description := jsrt.Get(responseSchema, "description")
			descT := ""
			if s, ok := description.(string); ok {
				descT = strings.TrimSpace(s)
			}
			codeName := "default"
			if !jsrt.IsNil(codeV) {
				codeName = jsrt.ToString(codeV)
			}
			var name any
			switch {
			case isOpenAPI32(ctx.openapi) && summaryT != "":
				name = summaryT
			case descT != "":
				name = descT
			case jsrt.Truthy(re.name):
				name = re.name
			default:
				name = codeName
			}
			if len(requestAccept) == 0 {
				requestAccept = re.acceptHeader
			}
			response := jsonv.NewObject()
			response.Set("name", name)
			response.Set("body", re.body)
			response.Set("headers", append(append([]any{}, re.contentHeader...), headers...))
			response.Set("code", codeV)
			response.Set("originalRequest", original)
			response.Set("_postman_previewlanguage", previewLanguage(re.bodyType))
			responses = append(responses, response)
		}
	}
	return responses, requestAccept
}

// parameterExampleKeys is getParameterExampleKeys(context, operationItem, method).
func (ctx *context) parameterExampleKeys(operationItem any, method string) []string {
	var keys []string
	for _, param := range ctx.operationParams(operationItem, method) {
		if !jsrt.IsObject(param) {
			continue
		}
		if jsrt.Has(param, "$ref") {
			param = ctx.resolveSchema(param, false)
		}
		in := jsrt.Prop(param, "in")
		if in != "query" && in != "path" && in != "header" && in != "querystring" {
			continue
		}
		var examples any
		if in == "querystring" {
			examples = querystringExamples(param)
		} else {
			examples = jsrt.Prop(param, "examples")
		}
		if jsrt.IsObject(examples) {
			keys = append(keys, jsrt.Keys(examples)...)
		}
	}
	return jsrt.UniqStrings(keys)
}

// resolvePostmanRequest is resolvePostmanRequest(context, pathItem, path, method,
// requestMethod): the request definition and the collection variables it needs.
func (ctx *context) resolvePostmanRequest(pathItem any, path, method, requestMethod string) (*jsonv.Object, []any) {
	isAdditional := requestMethod != "" && isOpenAPI32(ctx.openapi)
	key := method
	operationItem := pathItem
	if isAdditional {
		key = "__postmanAdditionalOperation"
		o := jsonv.NewObject()
		o.Set("parameters", prop(pathItem, "parameters"))
		o.Set(key, jsrt.GetPath(pathItem, "additionalOperations", requestMethod))
		operationItem = o
	}
	operation := prop(operationItem, key)
	url := sanitizeUrl(path)
	base := ctx.resolveBaseURL(operation, pathItem)
	name := ctx.resolveName(operation, url)
	queryParams := ctx.resolveParams(operationItem, key, "query", nil)
	headers := ctx.resolveParams(operationItem, key, "header", nil)
	pathParams := ctx.resolveParams(operationItem, key, "path", nil)
	collectionVariables, pathVariables := filterCollectionAndPathVariables(url, pathParams)
	requestBody := ctx.resolveRequestBody(operation)
	authHelper := ctx.authHelper(jsrt.Get(operation, "security"))
	bodyHeaders, _ := jsrt.GetOr(requestBody, "headers", []any{}).([]any)
	headers = append(headers, bodyHeaders...)
	pathVariables = append(pathVariables, base.pathVariables...)
	collectionVariables = append(collectionVariables, base.collectionVariables...)
	preBaseURL := url
	url = base.baseURL + url
	paramKeys := ctx.parameterExampleKeys(operationItem, key)
	forKey := func(exampleKey string) keyedParams {
		ek := exampleKey
		q := ctx.resolveParams(operationItem, key, "query", &ek)
		h := ctx.resolveParams(operationItem, key, "header", &ek)
		p := ctx.resolveParams(operationItem, key, "path", &ek)
		_, pv := filterCollectionAndPathVariables(preBaseURL, p)
		h = append(h, bodyHeaders...)
		pv = append(pv, base.pathVariables...)
		return keyedParams{queryParams: q, headers: h, pathParams: pv}
	}
	request := jsonv.NewObject()
	request.Set("description", prop(operation, "description"))
	request.Set("url", url)
	request.Set("name", name)
	if requestMethod != "" {
		request.Set("method", requestMethod)
	} else {
		request.Set("method", strings.ToUpper(method))
	}
	params := jsonv.NewObject()
	params.Set("queryParams", queryParams)
	params.Set("pathParams", pathVariables)
	request.Set("params", params)
	request.Set("headers", headers)
	request.Set("body", jsrt.Get(requestBody, "body"))
	if ctx.opts.AlwaysInheritAuthentication {
		request.Set("auth", jsrt.Undefined)
	} else if authHelper != nil {
		request.Set("auth", authHelper)
	} else if jsrt.Truthy(jsrt.Get(operation, "security")) && !isEmptyArray(jsrt.Get(operation, "security")) {
		request.Set("auth", jsrt.Undefined)
	} else {
		request.Set("auth", nil)
	}
	responses, accept := ctx.resolveResponses(operation, request, paramKeys, forKey)
	if len(accept) > 0 {
		hs, _ := request.Value("headers").([]any)
		request.Set("headers", append(append([]any{}, hs...), accept...))
	}
	full := jsonv.NewObject()
	full.Assign(request)
	if responses == nil {
		responses = []any{}
	}
	full.Set("responses", responses)
	out := jsonv.NewObject()
	out.Set("name", name)
	out.Set("request", full)
	return out, collectionVariables
}

func isEmptyArray(v any) bool {
	a, ok := v.([]any)
	return ok && len(a) == 0
}

// ---- items ----

// generateRequestItemObject is utils.generateRequestItemObject(requestObject).
func generateRequestItemObject(requestObject *jsonv.Object) *jsonv.Object {
	item := sdk.NewItem(requestObject)
	req := item.Get("request").(*sdk.Obj)
	url := req.Get("url").(*sdk.Obj)
	for _, p := range iterValues(jsrt.Get(requestObject, "request.params.queryParams")) {
		sdk.URLAddQueryParams(url, p)
	}
	for _, h := range iterValues(jsrt.GetOr(requestObject, "request.headers", []any{})) {
		sdk.RequestAddHeader(req, h)
	}
	url.Get("variables").(*sdk.List).Assimilate(jsrt.GetOr(requestObject, "request.params.pathParams", []any{}))
	req.Set("auth", jsrt.GetOr(requestObject, "request.auth", nil))
	for _, r := range iterValues(jsrt.GetOr(requestObject, "request.responses", []any{})) {
		item.Get("responses").(*sdk.List).Add(generatePmResponseObject(r.(*jsonv.Object)))
	}
	ppb := jsonv.NewObject()
	ppb.Set("disableBodyPruning", true)
	item.Set("protocolProfileBehavior", ppb)
	return item.ToJSON().(*jsonv.Object)
}

func generatePmResponseObject(response *jsonv.Object) *sdk.Obj {
	origDef := jsonv.NewObject()
	origDef.Set("request", response.Value("originalRequest"))
	requestItem := generateRequestItemObject(origDef)
	urlJSON := jsrt.Get(requestItem, "request.url")
	original := jsonv.NewObject()
	original.Set("method", jsrt.Get(response, "originalRequest.method"))
	original.Set("url", urlJSON)
	queryParams := jsrt.GetOr(response, "originalRequest.params.queryParams", jsrt.GetOr(response, "originalRequest.url.query", []any{}))
	pathParams := jsrt.GetOr(response, "originalRequest.params.pathParams", jsrt.GetOr(requestItem, "request.url.variables.members", []any{}))
	if u, ok := urlJSON.(*jsonv.Object); ok {
		u.Set("variable", jsrt.GetOr(requestItem, "request.url.variables.members", []any{}))
		u.Set("query", []any{})
	} else {
		jsrt.Throw("TypeError", "Cannot set properties of undefined (setting 'variable')")
	}
	original.Set("header", jsrt.GetOr(response, "originalRequest.headers", []any{}))
	original.Set("body", jsrt.Get(requestItem, "request.body"))
	def := jsonv.NewObject()
	def.Set("name", response.Value("name"))
	def.Set("code", response.Value("code"))
	def.Set("header", response.Value("headers"))
	def.Set("body", response.Value("body"))
	def.Set("originalRequest", original)
	r := sdk.NewResponse(def)
	ou := r.Get("originalRequest").(*sdk.Obj).Get("url").(*sdk.Obj)
	ou.Get("query").(*sdk.List).Assimilate(queryParams)
	ou.Get("variables").(*sdk.List).Assimilate(pathParams)
	r.Set("_postman_previewlanguage", response.Value("_postman_previewlanguage"))
	return r
}

// ---- OAS 3.2 querystring ----

func querystringMediaType(param any) any {
	keys := jsrt.Keys(jsrt.Prop(param, "content"))
	var mt any
	if len(keys) > 0 {
		mt = jsrt.GetPath(param, "content", keys[0])
	} else {
		mt = jsrt.GetPath(param, "content", "undefined")
	}
	if !jsrt.Truthy(mt) {
		return jsonv.NewObject()
	}
	return mt
}

func querystringExamples(param any) any {
	if e := jsrt.Prop(querystringMediaType(param), "examples"); jsrt.Truthy(e) {
		return e
	}
	if e := jsrt.Prop(param, "examples"); jsrt.Truthy(e) {
		return e
	}
	return jsonv.NewObject()
}

func expandQuerystringSchema(param, schema any) []any {
	mt := querystringMediaType(param)
	examples := querystringExamples(param)
	var mediaExample any = jsrt.Prop(mt, "example")
	if jsrt.IsUndef(mediaExample) {
		vals := iterValues(examples)
		if len(vals) > 0 {
			mediaExample = jsrt.Prop(vals[0], "value")
		}
	}
	properties := jsrt.Get(schema, "properties")
	var required []any
	if r, ok := jsrt.Get(schema, "required").([]any); ok {
		required = r
	}
	if !jsrt.IsObject(properties) || jsrt.IsEmpty(properties) {
		return []any{}
	}
	var out []any
	for _, name := range jsrt.Keys(properties) {
		ps := jsrt.Prop(properties, name)
		enc := jsrt.GetPath(mt, "encoding", name)
		if jsrt.IsUndef(enc) {
			enc = jsonv.NewObject()
		}
		p := jsonv.NewObject()
		p.Set("name", name)
		p.Set("in", "query")
		if jsrt.IsObject(ps) {
			p.Set("description", jsrt.Prop(ps, "description"))
			p.Set("required", jsrt.IndexOf(required, name) != -1)
			p.Set("deprecated", jsrt.Truthy(jsrt.Prop(ps, "deprecated")))
		} else {
			p.Set("description", jsrt.Undefined)
			p.Set("required", jsrt.IndexOf(required, name) != -1)
			p.Set("deprecated", false)
		}
		p.Set("schema", ps)
		p.Set("style", jsrt.Prop(enc, "style"))
		p.Set("explode", jsrt.Prop(enc, "explode"))
		p.Set("allowReserved", jsrt.Prop(enc, "allowReserved"))
		if jsrt.IsObject(mediaExample) && jsrt.Has(mediaExample, name) {
			p.Set("example", jsrt.Prop(mediaExample, name))
		}
		exs := jsonv.NewObject()
		for _, en := range jsrt.Keys(examples) {
			ex := jsrt.Prop(examples, en)
			if jsrt.HasPath(ex, "value", name) {
				v := jsonv.NewObject()
				v.Set("value", jsrt.GetPath(ex, "value", name))
				exs.Set(en, v)
			}
		}
		p.Set("examples", exs)
		out = append(out, p)
	}
	return out
}
