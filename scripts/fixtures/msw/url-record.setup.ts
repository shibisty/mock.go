// Vitest setup file that records @msw/url's matchPattern() calls for mock.go fixtures.
// Copied to <msw-url>/.mockgo/ by scripts/fixtures/msw/export.sh.
import { vi, expect } from 'vitest'
import { join } from 'node:path'
import { recordCalls } from './encode'

const callsFile = join(process.env.MOCKGO_OUT as string, 'url-calls.jsonl')

function currentTest(): string | undefined {
  const state = expect.getState()
  const file = state.testPath ? state.testPath.slice(process.cwd().length + 1) : ''
  return `${file} > ${state.currentTestName ?? ''}`
}

vi.mock('../src/index.ts', async (importOriginal) => {
  const mod = (await importOriginal()) as Record<string, any>
  return { ...mod, matchPattern: recordCalls(callsFile, '@msw/url', 'matchPattern', mod.matchPattern, () => ({ test: currentTest() })) }
})
