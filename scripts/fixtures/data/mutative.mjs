// Records mutative's patches for random draft changes: testdata/data/mutative.jsonl.
//
//   node mutative.mjs <msw-data-checkout> > mutative.jsonl
//
// Each case is a base value, a list of operations (set, delete, push, splice at a path)
// and what mutative's create(base, recipe, { enablePatches: true }) returns: the next
// state, the patches and the inverse patches, plus apply(next, inverse).
import { createRequire } from 'node:module'
import path from 'node:path'

const root = path.resolve(process.argv[2])
const require = createRequire(path.join(root, 'package.json'))
const { create, apply } = require('mutative')

let seed = 0x5eed
function rand() {
  seed = (seed + 0x6d2b79f5) | 0
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296
}
const pick = (xs) => xs[Math.floor(rand() * xs.length)]
const int = (n) => Math.floor(rand() * n)

function randomValue(depth) {
  const r = rand()
  if (depth <= 0 || r < 0.45) return pick([1, 2, 3, 'a', 'b', true, null, 0])
  if (r < 0.75) {
    const o = {}
    for (let i = 0, n = int(4); i < n; i++) o[pick(['x', 'y', 'z', 'w'])] = randomValue(depth - 1)
    return o
  }
  return Array.from({ length: int(4) }, () => randomValue(depth - 1))
}

// containers lists the paths of the objects and arrays in a value.
function containers(v, p = [], out = []) {
  if (Array.isArray(v)) {
    out.push([p, 'array', v.length])
    v.forEach((e, i) => containers(e, p.concat(i), out))
  } else if (v && typeof v === 'object') {
    out.push([p, 'object', Object.keys(v)])
    for (const k of Object.keys(v)) containers(v[k], p.concat(k), out)
  }
  return out
}

function at(v, p) {
  for (const k of p) v = v[k]
  return v
}

function randomOps(base) {
  const ops = []
  let current = structuredClone(base)
  for (let i = 0, n = 1 + int(4); i < n; i++) {
    const cs = containers(current)
    const [p, kind, info] = pick(cs)
    let op
    if (kind === 'object') {
      const key = rand() < 0.7 && info.length ? pick(info) : pick(['x', 'y', 'z', 'w', 'v'])
      const r = rand()
      op = r < 0.7 ? ['set', p.concat(key), rand() < 0.2 ? at(current, p)[key] : randomValue(2)] : ['delete', p.concat(key)]
    } else {
      const r = rand()
      if (r < 0.35 && info > 0) op = ['set', p.concat(int(info)), randomValue(1)]
      else if (r < 0.6) op = ['push', p, ...Array.from({ length: 1 + int(2) }, () => randomValue(1))]
      else if (r < 0.9) op = ['splice', p, int(info + 1), int(3), ...Array.from({ length: int(3) }, () => randomValue(1))]
      else op = ['set', p.concat('length'), int(info + 1)]
    }
    ops.push(op)
    current = create(current, (d) => run(d, op))
  }
  return ops
}

function run(draft, op) {
  const [kind, p, ...rest] = op
  // Values are copied: the recorded operations must not change with the draft.
  const args = structuredClone(rest)
  if (kind === 'push' || kind === 'splice') {
    const target = at(draft, p)
    if (kind === 'push') target.push(...args)
    else target.splice(args[0], args[1], ...args.slice(2))
    return
  }
  const target = at(draft, p.slice(0, -1))
  const key = p[p.length - 1]
  if (kind === 'set') target[key] = args[0]
  else delete target[key]
}

const undef = (k, v) => (v === undefined ? { $undefined: true } : v)

for (let i = 0; i < 2000; i++) {
  let base = randomValue(3)
  if (!base || typeof base !== 'object') base = { x: base }
  const ops = randomOps(base)
  const [state, patches, inverse] = create(
    base,
    (d) => {
      for (const op of ops) run(d, op)
    },
    { enablePatches: true, strict: false },
  )
  const restored = apply(state, inverse)
  process.stdout.write(
    JSON.stringify({ base, ops, state, patches, inverse, restored }, undef) + '\n',
  )
}
