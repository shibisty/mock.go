// Records V8's Array.prototype.sort with @msw/data's comparator on random keys, some of
// them undefined (inconsistent comparisons): testdata/data/sort.jsonl.
//
//   node sort.mjs > sort.jsonl
let seed = 0x50f7
function rand() {
  seed = (seed + 0x6d2b79f5) | 0
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296
}
const int = (n) => Math.floor(rand() * n)
for (let c = 0; c < 300; c++) {
  const n = int(c < 200 ? 70 : 600)
  const kind = int(4)
  const keys = Array.from({ length: n }, () => {
    const r = rand()
    if (r < 0.15) return undefined
    if (kind === 0) return int(10)
    if (kind === 1) return ['a', 'b', 'c', 'ab', 'B', ''][int(6)]
    if (kind === 2) return r < 0.5 ? int(5) : String(int(5))
    return int(n)
  })
  const direction = rand() < 0.5 ? 'asc' : 'desc'
  const items = keys.map((k, i) => ({ i, k }))
  items.sort((left, right) => {
    if (left.k > right.k) return direction === 'asc' ? 1 : -1
    if (left.k < right.k) return direction === 'asc' ? -1 : 1
    return 0
  })
  process.stdout.write(
    JSON.stringify({ keys: keys.map((k) => (k === undefined ? { $undefined: true } : k)), direction, order: items.map((x) => x.i) }) + '\n',
  )
}
