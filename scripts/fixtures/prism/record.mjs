#!/usr/bin/env node
// Records Prism's test harness for mock.go.
//
// For every spec file in <prism>/test-harness/specs it starts Prism exactly as the harness
// does, puts a recording HTTP proxy in front of it, runs the harness's curl command against
// the proxy and writes one JSON line per spec file:
//
//   {"file", "test", "server": [args], "exchanges": [{"request", "response"}], "error"?}
//
// request:  {method, target, headers: [[name, value]] (raw order and case), body}
// response: {status, statusText, headers: [[name, value]], body}
// Bodies are UTF-8 strings, or {"$bytes": base64} when they are not valid UTF-8.
//
// Usage: node record.mjs <prism-root> <out.jsonl> [jobs] [specs-dir]
// specs-dir defaults to the harness (<prism-root>/test-harness/specs); mock.go's own extra
// cases live in scripts/fixtures/prism/specs.
// Never imported by mock.go itself; see scripts/fixtures/prism/export.sh.

import { spawn } from 'node:child_process'
import { readFileSync, readdirSync, statSync, writeFileSync, mkdtempSync, rmSync } from 'node:fs'
import { createServer, request as httpRequest } from 'node:http'
import { tmpdir } from 'node:os'
import { join, relative } from 'node:path'

const [prismRoot, outFile, jobsArg, specsArg] = process.argv.slice(2)
if (!prismRoot || !outFile) {
  console.error('usage: record.mjs <prism-root> <out.jsonl> [jobs]')
  process.exit(2)
}
const jobs = Number(jobsArg ?? 6)
const specsDir = specsArg ?? join(prismRoot, 'test-harness', 'specs')
const cli = join(prismRoot, 'packages', 'cli', 'dist', 'index.js')

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    return statSync(path).isDirectory() ? walk(path) : name.endsWith('.txt') ? [path] : []
  })
}

// Same parser as test-harness/helpers.ts.
function parseSpecFile(text) {
  const parts = text.split(/====(server|test|spec|command|expect|expect-loose|expect-keysOnly)====\r?\n/gi)
  const get = (name) => {
    const i = parts.findIndex((p) => p === name)
    return i < 0 ? undefined : parts[i + 1]
  }
  return { test: get('test'), spec: get('spec'), server: get('server'), command: get('command') }
}

function body(buf) {
  if (buf.length === 0) return ''
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(buf)
  } catch {
    return { $bytes: buf.toString('base64') }
  }
}

function pairs(rawHeaders) {
  const out = []
  for (let i = 0; i < rawHeaders.length; i += 2) out.push([rawHeaders[i], rawHeaders[i + 1]])
  return out
}

function startPrism(args, cwd) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [cli, ...args], { cwd, env: { ...process.env, FORCE_COLOR: '0' } })
    let output = ''
    let done = false
    const finish = (ok) => {
      if (done) return
      done = true
      clearTimeout(timer)
      resolve({ child, ok, output })
    }
    const onData = (chunk) => {
      output += chunk
      if (output.includes('Prism is listening')) finish(true)
    }
    child.stdout.on('data', onData)
    child.stderr.on('data', onData)
    child.on('exit', () => finish(false))
    const timer = setTimeout(() => finish(false), 15000)
  })
}

function stop(child) {
  return new Promise((resolve) => {
    if (child.exitCode != null) return resolve()
    child.once('exit', () => resolve())
    child.kill('SIGTERM')
    setTimeout(() => child.kill('SIGKILL'), 3000)
  })
}

function recordingProxy(targetPort, exchanges) {
  const server = createServer((req, res) => {
    const chunks = []
    req.on('data', (c) => chunks.push(c))
    req.on('end', () => {
      const reqBody = Buffer.concat(chunks)
      const entry = {
        request: { method: req.method, target: req.url, headers: pairs(req.rawHeaders), body: body(reqBody) },
      }
      exchanges.push(entry)
      const upstream = httpRequest(
        { host: '127.0.0.1', port: targetPort, method: req.method, path: req.url, headers: req.headers },
        (up) => {
          const out = []
          up.on('data', (c) => out.push(c))
          up.on('end', () => {
            const resBody = Buffer.concat(out)
            entry.response = {
              status: up.statusCode,
              statusText: up.statusMessage,
              headers: pairs(up.rawHeaders),
              body: body(resBody),
            }
            res.writeHead(up.statusCode, up.statusMessage, up.rawHeaders)
            res.end(resBody)
          })
        },
      )
      upstream.on('error', (err) => {
        entry.error = String(err)
        res.writeHead(599)
        res.end()
      })
      upstream.end(reqBody)
    })
  })
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve(server)))
}

function runShell(command, timeoutMs) {
  return new Promise((resolve) => {
    const child = spawn(command, { shell: true, detached: true })
    let stderr = ''
    child.stdout.resume()
    child.stderr.on('data', (c) => (stderr += c))
    const timer = setTimeout(() => {
      try {
        process.kill(-child.pid, 'SIGKILL')
      } catch {}
    }, timeoutMs)
    child.on('close', (status, signal) => {
      clearTimeout(timer)
      resolve({ status, signal: signal ?? undefined, stderr: stderr.slice(-500) })
    })
  })
}

async function recordOne(file, port) {
  const parsed = parseSpecFile(readFileSync(file, 'utf8'))
  const rel = relative(specsDir, file).split('\\').join('/')
  const work = mkdtempSync(join(tmpdir(), 'mockgo-prism-'))
  const specPath = join(work, 'spec.yml')
  writeFileSync(specPath, parsed.spec)
  // The harness passes the server line through a shell; the specs only use plain words.
  const args = parsed.server
    .trim()
    .replace('${document}', specPath)
    .split(/\s+/)
    .map((a) => (a === '4010' ? String(port) : a))
  const record = {
    file: rel,
    test: parsed.test?.trim(),
    server: parsed.server.trim().split(/\s+/),
    exchanges: [],
  }
  const prism = await startPrism(args, work)
  try {
    if (!prism.ok) {
      record.error = { startup: prism.output.slice(-2000) }
      return record
    }
    const proxy = await recordingProxy(port, record.exchanges)
    const proxyPort = proxy.address().port
    const command = parsed.command.trim().replace(/(localhost|127\.0\.0\.1):4010/g, `127.0.0.1:${proxyPort}`)
    // Asynchronous: the recording proxy runs in this process and must keep serving.
    record.curl = await runShell(command, 20000)
    await new Promise((r) => proxy.close(r))
    return record
  } finally {
    await stop(prism.child)
    rmSync(work, { recursive: true, force: true })
  }
}

const files = walk(specsDir).sort()
const results = new Array(files.length)
let next = 0
await Promise.all(
  Array.from({ length: jobs }, async (_, worker) => {
    const port = 4110 + worker
    while (next < files.length) {
      const i = next++
      results[i] = await recordOne(files[i], port)
      process.stderr.write(`[${i + 1}/${files.length}] ${results[i].file}\n`)
    }
  }),
)
writeFileSync(outFile, results.map((r) => JSON.stringify(r)).join('\n') + '\n')
console.error(`recorded ${results.length} spec files to ${outFile}`)
