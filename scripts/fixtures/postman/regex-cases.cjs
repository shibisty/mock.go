// Prints, for each pattern and input below, whether new RegExp(pattern, 'u') matches the
// input (or that the pattern is a syntax error): the expectations of internal/jsregex.
//
//   node regex-cases.cjs > internal/jsregex/testdata/cases.json
'use strict';
const cases = [
  ['abc', ['abc', 'xabcx', 'ab']], ['^abc$', ['abc', 'abcd']], ['a|b|c', ['b', 'd']],
  ['(?=.*[a-z])(?=.*[A-Z])(?=.*[0-9])', ['aA1', 'aa1', 'AB1x']],
  ['^(?!.*\\s).{8,}$', ['abcdefgh', 'abc defgh', 'short']],
  ['(?<=\\$)\\d+', ['$100', '100']], ['(?<!\\$)\\b\\d+', ['$100', 'x 100']],
  ['(a+)\\1', ['aaaa', 'ab']], ['(?<x>[a-z])\\k<x>', ['aa', 'ab']], ['\\k<y>(?<y>b)', ['b', 'bb']],
  ['a{2,3}', ['a', 'aa', 'aaaa']], ['a{2,}', ['a', 'aaa']], ['a{2}', ['aa', 'a']], ['a*?b', ['aaab']],
  ['a+?', ['aaa']], ['a??b', ['b', 'ab']], ['[a-c]+', ['bbb', 'xyz']], ['[^a-c]', ['abc', 'abd']],
  ['[\\d\\s]', ['1', ' ', 'x']], ['[\\D]', ['1', 'x']], ['\\W', ['a', '!']], ['\\S', [' ', 'a']],
  ['\\x41', ['A', 'B']], ['\\u0041', ['A']], ['\\u{1F600}', ['😀', 'x']], ['\\cJ', ['\n', 'J']],
  ['\\t\\n\\r\\v\\f', ['\t\n\r\v\f']], ['\\0', ['\0', '0']], ['[\\b]', ['\b', 'b']],
  ['\\bfoo\\b', ['a foo b', 'afoob']], ['\\Bfoo', ['afoo', 'foo']], ['.', ['\n', 'x', '']],
  ['[.]', ['.', 'x']], ['\\.', ['.', 'x']], ['\\/', ['/']], ['[-a]', ['-', 'a', 'b']], ['[a-]', ['-']],
  ['[\\-]', ['-']], ['\\ud83d\\ude00', ['😀']], ['(?:ab)+', ['abab', 'a']], ['(a)|(b)', ['b']],
  ['()', ['']], ['(a*)*b', ['aaab', 'aaa']], ['^$', ['', 'a']], ['x*', ['']],
  ['\\-', ['-']], ['\\_', ['_']], ['a{', ['a{']], ['a{1', ['a']], ['{1}', ['x']], ['a**', ['a']],
  ['(?<a>x)(?<a>y)', ['xy']], ['\\k<nope>', ['x']], ['(', ['x']], [')', ['x']], ['[', ['x']],
  ['[b-a]', ['a']], ['a{3,2}', ['aaa']], ['\\2(a)', ['a']], ['(?=a)*', ['a']], ['\\c1', ['x']],
  ['\\u{110000}', ['x']], ['\\xZZ', ['x']], ['\\uZZZZ', ['x']], ['(?x)', ['x']], ['\\', ['x']],
  ['[\\w-]', ['-', 'a']], ['[\\d-z]', ['x']], ['01\\d', ['012']], ['\\s+', ['   ', 'x']],
];
const out = [];
for (const [p, inputs] of cases) {
  let re = null;
  try { re = new RegExp(p, 'u'); } catch (e) { out.push({ pattern: p, error: true }); continue; }
  for (const s of inputs) out.push({ pattern: p, input: s, match: re.test(s) });
}
console.log(JSON.stringify(out, null, 1));
