// Shared fixture encoding for mock.go.
//
// Fixtures are JSON Lines. Values that JSON cannot carry are written as single-key
// objects whose key starts with "$", and the Go side (internal/fixture) decodes them:
//
//   {"$undefined": true}             undefined
//   {"$number": "NaN"}               NaN, Infinity, -Infinity, -0
//   {"$url": "https://..."}          URL
//   {"$regexp": [source, flags]}     RegExp
//   {"$headers": [[name, value]]}    Headers (in iteration order)
//   {"$map": [[key, value]]}         Map
//   {"$set": [value]}                Set
//   {"$function": "name"}            function (not callable from Go; name only)
//   {"$request": {...}}              Request: method, url, headers, body
//   {"$response": {...}}             Response: status, statusText, type, headers, body
//   {"$error": {name, message}}      Error
//   {"$bytes": "base64"}             ArrayBuffer / SharedArrayBuffer / typed array / non-UTF-8 body
//   {"$file": {name, type, body}}    File or Blob (a Blob has no name)
//   {"$formdata": [[name, value]]}   FormData; values are strings or $file
//   {"$url": "..."}                  also used for a DOM Location (its href)
//   {"$object": {...}}               plain object that has a "$" key of its own
//
// Request and Response bodies are read from clones, so encoding never consumes the
// original. That makes encodeAsync asynchronous; encodeSync is used when no body is
// involved and writes "$pending" for bodies.

import { appendFileSync, mkdirSync } from 'node:fs'
import { dirname } from 'node:path'

type Encoded = unknown

// Requests and responses may come from another realm (jsdom, undici), where instanceof
// against this realm's classes fails; the toStringTag identifies them anyway.
function tag(value: unknown): string {
  return Object.prototype.toString.call(value)
}
function isRequest(value: unknown): value is Request {
  return (typeof Request !== 'undefined' && value instanceof Request) || tag(value) === '[object Request]'
}
function isResponse(value: unknown): value is Response {
  return (typeof Response !== 'undefined' && value instanceof Response) || tag(value) === '[object Response]'
}
function isFormData(value: unknown): value is FormData {
  return tag(value) === '[object FormData]'
}
function isBlob(value: unknown): value is Blob {
  const t = tag(value)
  return t === '[object Blob]' || t === '[object File]'
}
function isHeaders(value: unknown): value is Headers {
  return (typeof Headers !== 'undefined' && value instanceof Headers) || tag(value) === '[object Headers]'
}

function encodeNumber(n: number): Encoded {
  if (Number.isNaN(n)) return { $number: 'NaN' }
  if (n === Infinity) return { $number: 'Infinity' }
  if (n === -Infinity) return { $number: '-Infinity' }
  if (Object.is(n, -0)) return { $number: '-0' }
  return n
}

function decodeUtf8(bytes: Uint8Array): string | null {
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    return null
  }
}

async function encodeBody(body: ArrayBuffer | null): Promise<Encoded> {
  if (body == null) return null
  const bytes = new Uint8Array(body)
  const text = decodeUtf8(bytes)
  return text != null ? text : { $bytes: Buffer.from(bytes).toString('base64') }
}

async function fileInfo(blob: Blob, body: Promise<Encoded>): Promise<Encoded> {
  const info: Record<string, unknown> = { type: blob.type, body: await body }
  if ('name' in blob) info.name = (blob as File).name
  return info
}

function syncFileInfo(blob: Blob): Encoded {
  const info: Record<string, unknown> = { type: blob.type, body: { $pending: true } }
  if ('name' in blob) info.name = (blob as File).name
  return info
}

function headerList(headers: Headers): Array<[string, string]> {
  return Array.from(headers.entries())
}

async function readBody(message: Request | Response): Promise<Encoded> {
  if (message.bodyUsed) return { $consumed: true }
  if (message.body == null) return null
  try {
    return await encodeBody(await message.clone().arrayBuffer())
  } catch (error) {
    return { $unreadable: String(error) }
  }
}

export async function encodeAsync(value: unknown, depth = 0): Promise<Encoded> {
  if (depth > 32) return { $deep: true }
  if (isRequest(value)) {
    return {
      $request: {
        method: value.method,
        url: value.url,
        headers: headerList(value.headers),
        body: await readBody(value),
      },
    }
  }
  if (isResponse(value)) {
    return {
      $response: {
        status: value.status,
        statusText: value.statusText,
        type: value.type,
        headers: headerList(value.headers),
        body: await readBody(value),
      },
    }
  }
  if (isBlob(value)) {
    return { $file: await fileInfo(value, encodeBody(await value.arrayBuffer())) }
  }
  if (isFormData(value)) {
    return {
      $formdata: await Promise.all(
        Array.from(value.entries()).map(async ([k, v]) => [k, await encodeAsync(v, depth + 1)]),
      ),
    }
  }
  if (Array.isArray(value)) {
    return Promise.all(value.map((v) => encodeAsync(v, depth + 1)))
  }
  if (value instanceof Map) {
    return {
      $map: await Promise.all(
        Array.from(value.entries()).map(async ([k, v]) => [
          await encodeAsync(k, depth + 1),
          await encodeAsync(v, depth + 1),
        ]),
      ),
    }
  }
  if (value instanceof Set) {
    return { $set: await Promise.all(Array.from(value).map((v) => encodeAsync(v, depth + 1))) }
  }
  if (isPlainObject(value)) {
    const out: Record<string, Encoded> = {}
    for (const [k, v] of Object.entries(value)) out[k] = await encodeAsync(v, depth + 1)
    return wrapDollar(out)
  }
  return encodeSync(value, depth)
}

export function encodeSync(value: unknown, depth = 0): Encoded {
  if (depth > 32) return { $deep: true }
  if (value === undefined) return { $undefined: true }
  if (value === null || typeof value === 'boolean' || typeof value === 'string') return value
  if (typeof value === 'number') return encodeNumber(value)
  if (typeof value === 'bigint') return { $bigint: value.toString() }
  if (typeof value === 'function') return { $function: value.name || '' }
  if (typeof value === 'symbol') return { $symbol: value.description ?? '' }
  if (value instanceof URL) return { $url: value.href }
  if (value instanceof RegExp) return { $regexp: [value.source, value.flags] }
  if (isHeaders(value)) {
    return { $headers: headerList(value) }
  }
  if (value instanceof Error) return { $error: { name: value.name, message: value.message } }
  if (value instanceof ArrayBuffer || tag(value) === '[object SharedArrayBuffer]') {
    return { $bytes: Buffer.from(new Uint8Array(value as ArrayBuffer)).toString('base64') }
  }
  if (tag(value) === '[object Location]') return { $url: (value as Location).href }
  if (isBlob(value)) return { $file: syncFileInfo(value) }
  if (isFormData(value)) {
    return {
      $formdata: Array.from(value.entries()).map(([k, v]) => [k, encodeSync(v, depth + 1)]),
    }
  }
  if (ArrayBuffer.isView(value)) {
    return {
      $bytes: Buffer.from(value.buffer, value.byteOffset, value.byteLength).toString('base64'),
    }
  }
  if (isRequest(value)) {
    return {
      $request: {
        method: value.method,
        url: value.url,
        headers: headerList(value.headers),
        body: { $pending: true },
      },
    }
  }
  if (isResponse(value)) {
    return {
      $response: {
        status: value.status,
        statusText: value.statusText,
        type: value.type,
        headers: headerList(value.headers),
        body: { $pending: true },
      },
    }
  }
  if (Array.isArray(value)) return value.map((v) => encodeSync(v, depth + 1))
  if (value instanceof Map) {
    return {
      $map: Array.from(value.entries()).map(([k, v]) => [
        encodeSync(k, depth + 1),
        encodeSync(v, depth + 1),
      ]),
    }
  }
  if (value instanceof Set) return { $set: Array.from(value).map((v) => encodeSync(v, depth + 1)) }
  if (isPlainObject(value)) {
    const out: Record<string, Encoded> = {}
    for (const [k, v] of Object.entries(value as object)) out[k] = encodeSync(v, depth + 1)
    return wrapDollar(out)
  }
  return { $unsupported: Object.prototype.toString.call(value) }
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (value === null || typeof value !== 'object') return false
  const proto = Object.getPrototypeOf(value)
  return proto === Object.prototype || proto === null
}

function wrapDollar(obj: Record<string, Encoded>): Encoded {
  return Object.keys(obj).some((k) => k.startsWith('$')) ? { $object: obj } : obj
}

let order = 0

/** A per-process sequence number, taken synchronously when something happens. */
export function nextOrder(): number {
  return ++order
}

export function writeRecord(file: string, record: unknown): void {
  mkdirSync(dirname(file), { recursive: true })
  appendFileSync(file, JSON.stringify(record) + '\n')
}

function isThenable(value: unknown): value is PromiseLike<unknown> {
  return (
    value != null &&
    (typeof value === 'object' || typeof value === 'function') &&
    typeof (value as { then?: unknown }).then === 'function'
  )
}

// Whether encoding the values needs to read a body (asynchronously), at any depth of
// arrays and plain objects.
function involvesBodies(values: Array<unknown>, depth = 0): boolean {
  if (depth > 8) return false
  return values.some(
    (v) =>
      isRequest(v) ||
      isResponse(v) ||
      isBlob(v) ||
      isFormData(v) ||
      (Array.isArray(v) && involvesBodies(v, depth + 1)) ||
      (isPlainObject(v) && involvesBodies(Object.values(v), depth + 1)),
  )
}

/**
 * Wraps a function so that every call is appended to `file` as
 * {"module", "fn", ...context(), "args", "result" | "throws"}; context() describes the
 * running test, e.g. {"test": "...", "location": "http://localhost/"}.
 * Arguments are encoded before the call, so mutation by the callee is not recorded.
 */
export function recordCalls<F extends (...args: Array<any>) => any>(
  file: string,
  module: string,
  fn: string,
  original: F,
  context: () => Record<string, unknown>,
): F {
  const wrapped = function (this: unknown, ...args: Array<any>) {
    const ctx = context()
    const seq = nextOrder()
    const asyncArgs = involvesBodies(args)
    const encodedArgs = asyncArgs ? encodeAsync(args) : Promise.resolve(encodeSync(args))
    const write = (outcome: Record<string, unknown>) =>
      encodedArgs.then((a) => writeRecord(file, { module, fn, ...ctx, order: seq, args: a, ...outcome }))

    let result: unknown
    try {
      result = original.apply(this, args)
    } catch (error) {
      void write({ throws: encodeSync(error) })
      throw error
    }
    if (isThenable(result)) {
      return Promise.resolve(result).then(
        async (value) => {
          await write({ async: true, result: await encodeAsync(value) })
          return value
        },
        async (error) => {
          await write({ async: true, throws: encodeSync(error) })
          throw error
        },
      )
    }
    if (involvesBodies([result])) {
      void encodeAsync(result).then((r) => write({ result: r }))
    } else {
      void write({ result: encodeSync(result) })
    }
    return result
  }
  Object.defineProperty(wrapped, 'name', { value: original.name })
  return wrapped as unknown as F
}
