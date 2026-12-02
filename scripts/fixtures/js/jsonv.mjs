#!/usr/bin/env node
// Records Node.js results of the JavaScript value functions that internal/jsonv reproduces:
// Number#toString, Number(string), JSON.stringify (plain and indented), JSON.parse errors
// and object key order.
//
//   node scripts/fixtures/js/jsonv.mjs > internal/jsonv/testdata/node.json

const numbers = [
  0, -0, 1, -1, 0.1, 0.5, 1.5, -2.75, 100, 1e21, 1e20, 123456789012345680000, 1.5e-7, 1e-7, 1e-6, 0.000001234,
  2 ** 53, -(2 ** 31), 2 ** 128, Number.MAX_VALUE, Number.MIN_VALUE, 1 / 3, 2 / 3, 123.456, 5e-324, 1.7976931348623157e308,
  NaN, Infinity, -Infinity,
]
const numberStrings = [
  '', ' ', ' 12 ', '12px', '0x10', '0X1f', '0o17', '0b101', '0b2', '1e3', '-1e-3', '.5', '5.', '+5', '-', '+', 'Infinity',
  '-Infinity', '+Infinity', 'infinity', '1_000', '\t\n42\r', ' 7 ', '1e400', '-1e400', '0x', '00012', 'NaN', '1.2.3',
]
const values = [
  null, true, false, 'plain', 'quote " backslash \\ slash /', 'controls \b\f\n\r\t \u0001 \u001f \u007f', 'unicode é 😀  ',
  [], {}, [1, 'a', null, [2, [3]]], { b: 1, a: [true, { c: null }], '2': 'two', '10': 'ten', '1': 'one', '-1': 'neg', '01': 'lead' },
  { nested: { empty: {}, list: [] } }, [-0, 1e21, 1e-7],
]
const badJSON = ['', '{', '[1,]', '{"a":}', 'tru', '"abc', '{"a" 1}', '01', '1.', '-', '"\\x"', '"a\tb"', '[1 2]', 'nul', '{}x']

const out = {
  numberToString: numbers.map((n) => [Object.is(n, -0) ? '-0' : String(n) === 'NaN' ? 'NaN' : n, String(n)]),
  stringToNumber: numberStrings.map((s) => [s, String(Number(s))]),
  stringify: values.map((v) => [v, JSON.stringify(v), JSON.stringify(v, null, 2)]),
  parseErrors: badJSON.map((s) => {
    try {
      JSON.parse(s)
      return [s, null]
    } catch (e) {
      return [s, e.message]
    }
  }),
}
// JSON cannot carry NaN, Infinity and -0: they are spelled as strings in numberToString.
out.numberToString = out.numberToString.map(([n, s]) => [typeof n === 'number' && !isFinite(n) ? String(n) : n, s])
process.stdout.write(JSON.stringify(out, null, 1) + '\n')
