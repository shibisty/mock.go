// A recording proxy in front of stripe-mock: forwards every request and writes the
// exchange (request and response) as a JSON line.
//
//   node record.mjs <listen port> <stripe-mock port> <out.jsonl>
//
// Run by export.sh while stripe-python's test suite talks to the proxy.
import fs from 'node:fs'
import http from 'node:http'

const [listen, upstream, out] = process.argv.slice(2)
const file = fs.createWriteStream(out, { flags: 'a' })
const keep = ['authorization', 'content-type', 'stripe-version', 'stripe-account', 'stripe-context', 'idempotency-key']

http.createServer((req, res) => {
  const chunks = []
  req.on('data', c => chunks.push(c))
  req.on('end', () => {
    const body = Buffer.concat(chunks)
    const headers = {}
    for (const k of keep) if (req.headers[k] !== undefined) headers[k] = req.headers[k]
    const up = http.request({ host: '127.0.0.1', port: upstream, method: req.method, path: req.url, headers: { ...headers, 'content-length': body.length } }, r => {
      const rc = []
      r.on('data', c => rc.push(c))
      r.on('end', () => {
        const rbody = Buffer.concat(rc)
        const rheaders = {}
        for (const k of ['content-type', 'stripe-mock-version', 'idempotency-key', 'stripe-account', 'stripe-version'])
          if (r.headers[k] !== undefined) rheaders[k] = r.headers[k]
        file.write(JSON.stringify({
          request: { method: req.method, url: req.url, headers, body: body.toString('base64') },
          response: { status: r.statusCode, headers: rheaders, body: rbody.toString('utf8') },
        }) + '\n')
        res.writeHead(r.statusCode, r.headers)
        res.end(rbody)
      })
    })
    up.on('error', e => { res.writeHead(502); res.end(String(e)) })
    up.end(body)
  })
}).listen(Number(listen), '127.0.0.1', () => console.error(`recording on ${listen} -> ${upstream}`))
