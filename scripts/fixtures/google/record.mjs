// Records what Google's Node.js client libraries read from mock/google's error responses.
//
//   node record.mjs cases.jsonl > clients.jsonl
//
// cases.jsonl comes from `go test ./google -run TestWriteClientCases` (MOCK_GOOGLE_CASES).
// For each case: google-gax's GoogleError.parseHttpError (the Cloud client libraries'
// REST transport; it reads the body with proto3-json-serializer) and the error that
// googleapis-common (the discovery-based clients, through gaxios) throws when a server
// answers with the case's status and body.
import fs from 'node:fs'
import http from 'node:http'
import { GoogleError } from 'google-gax'
import { createAPIRequest } from 'googleapis-common'

const cases = fs.readFileSync(process.argv[2], 'utf8').trim().split('\n').map(l => JSON.parse(l))

const server = http.createServer((req, res) => {
  const c = cases[Number(req.url.slice(1))]
  res.writeHead(c.status, { 'Content-Type': 'application/json; charset=UTF-8' })
  res.end(c.body)
})
await new Promise(r => server.listen(0, '127.0.0.1', r))
const port = server.address().port

const plain = v => JSON.parse(JSON.stringify(v ?? null))

for (const [i, c] of cases.entries()) {
  const out = { ...c }
  try {
    const e = GoogleError.parseHttpError(JSON.parse(c.body))
    out.gax = {
      code: e.code ?? null,
      message: e.message,
      reason: e.reason ?? null,
      domain: e.domain ?? null,
      errorInfoMetadata: plain(e.errorInfoMetadata),
      statusDetails: (e.statusDetails ?? []).map(d => ({ type: d.$type?.fullName ?? null, value: plain(d) })),
    }
  } catch (err) {
    out.gax = { exception: String(err) }
  }
  try {
    await createAPIRequest({
      options: { url: `http://127.0.0.1:${port}/${i}`, method: 'GET', retry: false },
      params: {}, requiredParams: [], pathParams: [], context: { _options: {} },
    })
    out.client = { resolved: true }
  } catch (err) {
    out.client = {
      status: err.status ?? null,
      code: err.code ?? null,
      message: err.message,
      // gaxios reads data.error into the error's cause (GaxiosError.extractAPIErrorFromResponse).
      apiStatus: err.cause?.status ?? null,
      apiCode: err.cause?.code ?? null,
      errors: plain(err.cause?.errors),
      details: plain(err.cause?.details),
      responseStatus: err.response?.status ?? null,
      dataMatches: JSON.stringify(err.response?.data) === JSON.stringify(JSON.parse(c.body)),
    }
  }
  process.stdout.write(JSON.stringify(out) + '\n')
}
server.close()
