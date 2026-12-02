// Vitest setup file that records MSW behaviour for mock.go fixtures.
//
// Two kinds of records go to $MOCKGO_OUT:
//   calls.jsonl      calls of MSW's pure functions (URL matching, cookies, MIME types,
//                    multipart and GraphQL parsing, HttpResponse factories), recorded from
//                    the "unit" project, which imports src/ directly;
//   exchanges.jsonl  every request a setupServer() instance saw in the "node" project and
//                    what happened to it (mocked response, passthrough, unhandled).
//
// Used by scripts/fixtures/msw/export.sh; never imported by mock.go itself.

import { vi, expect } from 'vitest'
import { join } from 'node:path'
import { recordCalls, encodeAsync, writeRecord, nextOrder } from './encode'

const { root, out } = vi.hoisted(() => ({
  root: process.env.MSW_ROOT as string,
  out: process.env.MOCKGO_OUT as string,
}))

const callsFile = join(out, 'calls.jsonl')
const exchangesFile = join(out, 'exchanges.jsonl')

function currentTest(): string | undefined {
  try {
    const state = expect.getState()
    const file = state.testPath ? state.testPath.slice(root.length + 1) : ''
    return `${file} > ${state.currentTestName ?? ''}`
  } catch {
    return undefined
  }
}

// The test and the environment it runs in: jsdom tests have a document location, which
// MSW uses to resolve relative URLs; Node.js tests do not (location is null).
function context(): Record<string, unknown> {
  return {
    test: currentTest(),
    location: typeof location !== 'undefined' ? location.href : null,
  }
}

function wrapModule(name: string, mod: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = { ...mod }
  for (const [key, value] of Object.entries(mod)) {
    if (typeof value !== 'function') continue
    if (key === 'HttpResponse') {
      out[key] = wrapStatics(name, key, value as unknown as Record<string, unknown>)
      continue
    }
    // Classes and type guards are not recorded.
    if (/^[A-Z]/.test(key) || key === 'isPath') continue
    out[key] = recordCalls(callsFile, name, key, value as any, context)
  }
  return out
}

function wrapStatics(module: string, cls: string, ctor: Record<string, unknown>): unknown {
  const statics = ['json', 'text', 'xml', 'html', 'arrayBuffer', 'formData', 'error']
  return new Proxy(ctor, {
    get(target, prop, receiver) {
      const value = Reflect.get(target, prop, receiver)
      if (typeof prop === 'string' && statics.includes(prop) && typeof value === 'function') {
        return recordCalls(callsFile, module, `${cls}.${prop}`, value.bind(target), context)
      }
      return value
    },
  })
}

// vi.mock must be called at the top level with literal paths. This file is copied to
// <msw>/.mockgo/ by export.sh, so the paths are relative to that folder.
vi.mock('../src/core/utils/matching/match-request-url.ts', async (importOriginal) =>
  wrapModule('core/utils/matching/match-request-url', await importOriginal()),
)
vi.mock('../src/core/utils/matching/normalize-path.ts', async (importOriginal) =>
  wrapModule('core/utils/matching/normalize-path', await importOriginal()),
)
vi.mock('../src/utils/get-clean-url-string.ts', async (importOriginal) =>
  wrapModule('utils/get-clean-url-string', await importOriginal()),
)
vi.mock('../src/core/utils/url/get-absolute-url.ts', async (importOriginal) =>
  wrapModule('core/utils/url/get-absolute-url', await importOriginal()),
)
vi.mock('../src/core/utils/url/is-absolute-url.ts', async (importOriginal) =>
  wrapModule('core/utils/url/is-absolute-url', await importOriginal()),
)
vi.mock('../src/core/utils/request/to-public-url.ts', async (importOriginal) =>
  wrapModule('core/utils/request/to-public-url', await importOriginal()),
)
vi.mock('../src/core/utils/request/get-all-accepted-mime-types.ts', async (importOriginal) =>
  wrapModule('core/utils/request/get-all-accepted-mime-types', await importOriginal()),
)
vi.mock('../src/core/utils/request/get-request-cookies.ts', async (importOriginal) =>
  wrapModule('core/utils/request/get-request-cookies', await importOriginal()),
)
vi.mock('../src/core/utils/internal/parse-multipart-data.ts', async (importOriginal) =>
  wrapModule('core/utils/internal/parse-multipart-data', await importOriginal()),
)
vi.mock('../src/core/utils/internal/is-string-equal.ts', async (importOriginal) =>
  wrapModule('core/utils/internal/is-string-equal', await importOriginal()),
)
vi.mock('../src/core/utils/internal/json-parse.ts', async (importOriginal) =>
  wrapModule('core/utils/internal/json-parse', await importOriginal()),
)
vi.mock('../src/graphql/parse-graphql-request.ts', async (importOriginal) =>
  wrapModule('graphql/parse-graphql-request', await importOriginal()),
)
vi.mock('../src/utils/is-common-asset-request.ts', async (importOriginal) =>
  wrapModule('utils/is-common-asset-request', await importOriginal()),
)
vi.mock('../src/http/http-response.ts', async (importOriginal) =>
  wrapModule('http/http-response', await importOriginal()),
)

vi.mock('@msw/url', async (importOriginal) => wrapModule('@msw/url', await importOriginal()))

// Exchanges: every setupServer() created by a test reports its traffic.
vi.mock('../lib/node/index.js', async (importOriginal) => {
  const mod = (await importOriginal()) as Record<string, any>
  const setupServer = (...handlers: Array<unknown>) => {
    const server = mod.setupServer(...handlers)
    const record = (kind: string) => async (payload: any) => {
      const entry: Record<string, unknown> = { kind, ...context(), order: nextOrder(), requestId: payload.requestId }
      if (payload.request) entry.request = await encodeAsync(payload.request)
      if (payload.response) entry.response = await encodeAsync(payload.response)
      writeRecord(exchangesFile, entry)
    }
    server.events.on('request:start', record('request:start'))
    server.events.on('request:match', record('request:match'))
    server.events.on('request:unhandled', record('request:unhandled'))
    server.events.on('response:mocked', record('response:mocked'))
    server.events.on('response:bypass', record('response:bypass'))
    server.events.on('unhandledException', async (payload: any) => {
      writeRecord(exchangesFile, {
        kind: 'unhandledException',
        ...context(),
        order: nextOrder(),
        requestId: payload.requestId,
        request: await encodeAsync(payload.request),
        error: { name: payload.error?.name, message: payload.error?.message },
      })
    })
    return server
  }
  return { ...mod, setupServer }
})
