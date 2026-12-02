// Records random scenarios of @msw/data collections: testdata/data/collections.jsonl.
//
//   node collections.mjs <msw-data-checkout> > collections.jsonl
//
// Each line is a scenario: schemas (a JSON form of the Zod schemas), relations, and
// steps (create, update with draft operations, delete, queries, ...), each with what
// @msw/data did: the result, the error, the hook events and every collection's records.
// Records are written as objects with "$r", a label from the order they were created
// in; a record already being written, or deeper than 3 levels, is only its label, and
// anything deeper than 5 levels is {"$d": 1}.
import { createRequire } from 'node:module'
import path from 'node:path'

const root = path.resolve(process.argv[2])
const require = createRequire(path.join(root, 'package.json'))
const { z } = require('zod')
const { Collection, kPrimaryKey } = await import(path.join(root, 'build/collection.mjs'))
const { Query } = await import(path.join(root, 'build/index.mjs'))

process.on('unhandledRejection', () => {})

let seed = Number(process.env.SEED ?? 0xda7a)
function rand() {
  seed = (seed + 0x6d2b79f5) | 0
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296
}
const pick = (xs) => xs[Math.floor(rand() * xs.length)]
const int = (n) => Math.floor(rand() * n)
const chance = (p) => rand() < p

// Schema specs and their Zod form.
function zodOf(spec, schemas) {
  if (typeof spec === 'string') {
    return { string: z.string(), number: z.number(), boolean: z.boolean(), email: z.email() }[spec]
  }
  const [kind, arg] = spec
  switch (kind) {
    case 'object':
      return z.object(Object.fromEntries(arg.map(([k, s]) => [k, zodOf(s, schemas)])))
    case 'array':
      return z.array(zodOf(arg, schemas))
    case 'optional':
      return zodOf(arg, schemas).optional()
    case 'nullable':
      return zodOf(arg, schemas).nullable()
    case 'schema':
      return z.lazy(() => schemas[arg])
    case 'union':
      return z.union(arg.map((s) => zodOf(s, schemas)))
  }
  throw new Error('spec ' + JSON.stringify(spec))
}

const str = () => pick(['a', 'b', 'c', 'John', 'Kate', 'x@mail.com'])
const num = () => pick([1, 2, 3, 4, 5, 10])

// Templates: collections (schema specs), relations, and value generators.
const templates = [
  {
    name: 'one',
    schemas: [
      ['object', [['code', 'string']]],
      ['object', [['id', 'number'], ['name', 'string'], ['country', ['optional', ['schema', 0]]]]],
    ],
    relations: () => [[1, [['country', 'one', [0], pick([{}, { unique: true }, { onDelete: 'cascade' }])]]]],
    value: (ci, ref) => (ci === 0 ? { code: pick(['us', 'uk', 'ca']) } : { id: num(), name: str(), ...(chance(0.7) ? { country: ref(0) } : {}) }),
    fields: { 0: [['code', () => pick(['us', 'uk', 'de'])]], 1: [['id', num], ['name', str], ['country', 'one:0'], ['country.code', () => pick(['fr', 'es'])]] },
  },
  {
    name: 'oneToMany',
    schemas: [
      ['object', [['id', 'number'], ['posts', ['optional', ['array', ['schema', 1]]]]]],
      ['object', [['title', 'string'], ['author', ['optional', ['schema', 0]]]]],
    ],
    relations: () => [
      [0, [['posts', 'many', [1], pick([{}, { unique: true }])]]],
      [1, [['author', 'one', [0], pick([{}, { unique: true }, { onDelete: 'cascade' }])]]],
    ],
    value: (ci, ref, refs) => (ci === 0 ? { id: num(), ...(chance(0.7) ? { posts: refs(1) } : {}) } : { title: str(), ...(chance(0.5) ? { author: ref(0) } : {}) }),
    fields: { 0: [['id', num], ['posts', 'many:1'], ['posts.0.title', str]], 1: [['title', str], ['author', 'one:0'], ['author.id', num]] },
  },
  {
    name: 'self',
    schemas: [['object', [['id', 'number'], ['children', ['optional', ['array', ['schema', 0]]]], ['parent', ['optional', ['schema', 0]]]]]],
    relations: () => [[0, [['children', 'many', [0], { role: 'hierarchy' }], ['parent', 'one', [0], { role: 'hierarchy' }]]]],
    value: (ci, ref, refs) => ({ id: num(), ...(chance(0.4) ? { parent: ref(0) } : chance(0.4) ? { children: refs(0) } : {}) }),
    fields: { 0: [['id', num], ['parent', 'one:0'], ['children', 'many:0']] },
  },
  {
    name: 'manyToMany',
    schemas: [
      ['object', [['id', 'number'], ['posts', ['optional', ['array', ['schema', 1]]]]]],
      ['object', [['title', 'string'], ['authors', ['optional', ['array', ['schema', 0]]]]]],
    ],
    relations: () => [
      [0, [['posts', 'many', [1], {}]]],
      [1, [['authors', 'many', [0], {}]]],
    ],
    value: (ci, ref, refs) => (ci === 0 ? { id: num(), ...(chance(0.8) ? { posts: refs(1) } : {}) } : { title: str() }),
    fields: { 0: [['id', num], ['posts', 'many:1'], ['posts.0.title', str]], 1: [['title', str], ['authors', 'many:0']] },
  },
  {
    name: 'plain',
    schemas: [
      ['object', [
        ['id', 'number'],
        ['name', ['optional', 'string']],
        ['tags', ['array', 'string']],
        ['address', ['object', [['city', 'string'], ['zip', ['optional', 'number']]]]],
        ['scores', ['optional', ['array', 'number']]],
        ['meta', ['nullable', ['object', [['flag', 'boolean']]]]],
      ]],
    ],
    relations: () => [],
    value: () => ({
      id: num(),
      ...(chance(0.6) ? { name: str() } : {}),
      tags: Array.from({ length: int(3) }, str),
      address: { city: str(), ...(chance(0.5) ? { zip: num() } : {}) },
      ...(chance(0.5) ? { scores: Array.from({ length: int(4) }, num) } : {}),
      meta: chance(0.5) ? null : { flag: chance(0.5) },
    }),
    fields: { 0: [['id', num], ['name', str], ['tags', 'array'], ['address.city', str], ['address', () => ({ city: str() })], ['scores', 'array'], ['meta', () => (chance(0.5) ? null : { flag: true })], ['meta.flag', () => chance(0.5)]] },
  },
  {
    name: 'arrayModel',
    schemas: [['array', ['object', [['id', 'number'], ['label', 'string']]]]],
    relations: () => [],
    value: () => Array.from({ length: int(4) }, () => ({ id: num(), label: str() })),
    fields: { 0: [['', 'array']] },
  },
]

function pathOf(p) {
  return p === '' ? [] : p.split('.').map((k) => (/^\d+$/.test(k) ? Number(k) : k))
}

function runScenario(index) {
  const template = templates[index % templates.length]
  const schemas = []
  for (const spec of template.schemas) schemas.push(null)
  template.schemas.forEach((spec, i) => (schemas[i] = zodOf(spec, schemas)))
  const relations = template.relations()
  return { template, schemas, relations }
}

async function main() {
  for (let s = 0; s < 240; s++) {
    const { template, schemas, relations } = runScenario(s)
    const labels = new Map() // primary key -> label
    const latest = new Map() // label -> record
    const counters = template.schemas.map(() => 0)
    const collections = schemas.map((schema) => new Collection({ schema }))
    let events = []
    const labelOf = (r) => labels.get(r[kPrimaryKey]) ?? '?'

    function snap(v, stack = [], depth = 0) {
      if (v === undefined) return { $u: 1 }
      if (v === null || typeof v !== 'object') return v
      if (depth > 5) return { $d: 1 }
      const isRec = kPrimaryKey in v
      if (isRec) {
        const label = labelOf(v)
        if (stack.includes(v[kPrimaryKey]) || depth > 3) return { $r: label }
        stack = stack.concat(v[kPrimaryKey])
        if (Array.isArray(v)) return { $r: label, $items: v.map((e) => snap(e, stack, depth + 1)) }
        const o = { $r: label }
        for (const k of Object.keys(v)) o[k] = snap(v[k], stack, depth + 1)
        return o
      }
      if (Array.isArray(v)) return v.map((e) => snap(e, stack, depth + 1))
      const o = {}
      for (const k of Object.keys(v)) o[k] = snap(v[k], stack, depth + 1)
      return o
    }

    collections.forEach((c, ci) => {
      c.hooks.on('create', (e) => {
        const label = `${ci}:${counters[ci]++}`
        labels.set(e.data.record[kPrimaryKey], label)
        events.push(['create', ci, label])
      })
      c.hooks.on('update', (e) => {
        events.push(['update', ci, e.data.path, snap(e.data.prevValue), snap(e.data.nextValue), snap(e.data.prevRecord, [], 2), snap(e.data.nextRecord, [], 2)])
      })
      c.hooks.on('delete', (e) => {
        events.push(['delete', ci, labelOf(e.data.deletedRecord)])
      })
    })
    for (const [ci, defs] of relations) {
      collections[ci].defineRelations(({ one, many }) =>
        Object.fromEntries(defs.map(([p, kind, foreign, opts]) => [p, (kind === 'one' ? one : many)(foreign.map((f) => collections[f]), opts)])),
      )
    }

    const alive = (ci) => collections[ci].all().map(labelOf)
    const refOf = (label) => ({ $ref: label })
    const ref = (ci) => {
      const a = alive(ci)
      return a.length && chance(0.85) ? refOf(pick(a)) : chance(0.5) ? null : undefined
    }
    const refs = (ci) => {
      const a = alive(ci)
      return Array.from({ length: int(3) }, () => (a.length ? refOf(pick(a)) : null)).filter(Boolean)
    }
    const resolve = (v) => {
      if (Array.isArray(v)) return v.map(resolve)
      if (v && typeof v === 'object') {
        if ('$ref' in v) {
          const pk = [...labels].find(([, l]) => l === v.$ref)?.[0]
          for (const c of collections) {
            const r = c.all().find((r) => r[kPrimaryKey] === pk)
            if (r) return r
          }
          return latest.get(v.$ref)
        }
        return Object.fromEntries(Object.entries(v).map(([k, e]) => [k, resolve(e)]))
      }
      return v
    }
    const strip = (v) => JSON.parse(JSON.stringify(v ?? null))

    const randomCond = (ci) => {
      const recs = collections[ci].all()
      if (!recs.length || chance(0.2)) return pick([null, { id: num() }])
      const r = pick(recs)
      const fields = template.fields[ci].filter(([p, g]) => typeof g === 'function' && !p.includes('.0.'))
      if (!fields.length) return null
      const [p] = pick(fields)
      const value = p.split('.').reduce((o, k) => (o == null ? undefined : o[k]), r)
      if (value === undefined || (value !== null && typeof value === 'object')) return { id: num() }
      return p.split('.').reduceRight((acc, k) => ({ [k]: acc }), value)
    }
    const randomOptions = (ci) => {
      const o = {}
      if (chance(0.2)) o.take = pick([1, 2, -1, -2, 0])
      if (chance(0.2)) o.skip = pick([0, 1, 2])
      if (chance(0.15)) o.strict = true
      if (chance(0.2)) o.orderBy = [[pick(['id', 'name', 'title', 'code']), pick(['asc', 'desc'])]]
      if (chance(0.1) && collections[ci].all().length) o.cursor = labelOf(pick(collections[ci].all()))
      return o
    }
    const randomOps = (ci) => {
      const ops = []
      for (let i = 0, n = 1 + int(2); i < n; i++) {
        const [p, gen] = pick(template.fields[ci])
        if (typeof gen === 'function') ops.push(['set', pathOf(p), gen()])
        else if (gen === 'array') {
          const r = rand()
          if (r < 0.4) ops.push(['push', pathOf(p), template.name === 'arrayModel' ? { id: num(), label: str() } : p === 'scores' ? num() : str()])
          else if (r < 0.7 || p === '') ops.push(['splice', pathOf(p), int(3), int(2)])
          else ops.push(['set', pathOf(p), []])
        } else {
          const [kind, f] = gen.split(':')
          const target = Number(f)
          if (kind === 'one') ops.push(['set', pathOf(p), ref(target) ?? null])
          else {
            const r = rand()
            if (r < 0.4) ops.push(['set', pathOf(p), refs(target)])
            else if (r < 0.7) {
              const a = alive(target)
              if (a.length) ops.push(['push', pathOf(p), refOf(pick(a))])
            } else ops.push(['splice', pathOf(p), 0, 1])
          }
        }
      }
      return ops
    }
    const runOps = (draft, ops) => {
      for (const [kind, p, ...args] of ops) {
        const values = resolve(args)
        if (kind === 'push' || kind === 'splice') {
          let t = draft
          for (const k of p) t = t[k]
          if (kind === 'push') t.push(...values)
          else t.splice(values[0], values[1], ...values.slice(2))
          continue
        }
        let t = draft
        for (const k of p.slice(0, -1)) t = t[k]
        if (kind === 'set') t[p[p.length - 1]] = values[0]
        else delete t[p[p.length - 1]]
      }
    }
    const toQuery = (cond) => (cond == null ? undefined : (q) => q.where(cond))
    const jsOptions = (o) => {
      const out = { ...o }
      if (o.orderBy) out.orderBy = o.orderBy.map(([p, d]) => p.split('.').reduceRight((acc, k) => ({ [k]: acc }), d))
      if (o.cursor) out.cursor = resolve(refOf(o.cursor))
      return out
    }

    const steps = []
    for (let i = 0; i < 30; i++) {
      const ci = int(collections.length)
      const r = rand()
      let step
      if (r < 0.35 || collections[ci].count() === 0) {
        step = ['create', ci, strip(template.value(ci, ref, refs))]
      } else if (r < 0.6) {
        const target = chance(0.6) ? { $ref: labelOf(pick(collections[ci].all())) } : randomCond(ci)
        step = ['update', ci, target, randomOps(ci), chance(0.1) ? { strict: true } : {}]
      } else if (r < 0.68) {
        step = ['updateMany', ci, randomCond(ci), randomOps(ci), randomOptions(ci)]
      } else if (r < 0.76) {
        step = ['delete', ci, chance(0.6) ? { $ref: labelOf(pick(collections[ci].all())) } : randomCond(ci), chance(0.1) ? { strict: true } : {}]
      } else if (r < 0.8) {
        step = ['deleteMany', ci, randomCond(ci), randomOptions(ci)]
      } else if (r < 0.88) {
        step = ['findFirst', ci, randomCond(ci), chance(0.1) ? { strict: true } : {}]
      } else if (r < 0.98) {
        step = ['findMany', ci, randomCond(ci), randomOptions(ci)]
      } else {
        step = ['clear', ci]
      }
      events = []
      const outcome = {}
      try {
        const c = collections[ci]
        let result
        switch (step[0]) {
          case 'create':
            result = await c.create(resolve(step[2]))
            break
          case 'update': {
            const target = step[2] && '$ref' in step[2] ? resolve(step[2]) : step[2] == null ? new Query(() => true) : toQuery(step[2])
            result = await c.update(target, { data: (d) => runOps(d, step[3]), ...step[4] })
            break
          }
          case 'updateMany':
            result = await c.updateMany(toQuery(step[2]) ?? new Query(() => true), { data: (d) => runOps(d, step[3]), ...jsOptions(step[4]) })
            break
          case 'delete': {
            const target = step[2] && '$ref' in step[2] ? resolve(step[2]) : step[2] == null ? new Query(() => true) : toQuery(step[2])
            result = c.delete(target, step[3])
            break
          }
          case 'deleteMany':
            result = c.deleteMany(toQuery(step[2]) ?? new Query(() => true), jsOptions(step[3]))
            break
          case 'findFirst':
            result = c.findFirst(toQuery(step[2]), step[3])
            break
          case 'findMany':
            result = c.findMany(toQuery(step[2]), jsOptions(step[3]))
            break
          case 'clear':
            result = c.clear()
            break
        }
        await new Promise((r) => setTimeout(r, 0))
        if (Array.isArray(result) && !(kPrimaryKey in result)) for (const x of result) latest.set(labelOf(x), x)
        else if (result && typeof result === 'object') latest.set(labelOf(result), result)
        outcome.result = snap(result)
      } catch (error) {
        await new Promise((r) => setTimeout(r, 0))
        outcome.error = { type: error.constructor.name, message: error.message, code: error.code }
      }
      outcome.events = events
      outcome.state = collections.map((c) => c.all().map((r) => snap(r)))
      steps.push([step, outcome])
    }
    process.stdout.write(JSON.stringify({ template: template.name, schemas: template.schemas, relations, steps }) + '\n')
  }
}

await main()
