import { expect, test } from 'vitest'
import { page } from './page'

const pages = () => Promise.resolve({ Hello: (p: { name: string }) => p.name, Count: (p: { n: number }) => p.n })

// The checks here are the @ts-expect-error lines: `npm run typecheck` fails
// when one of them stops being an error.
test('a page loaded on first use keeps its own props', () => {
  const Hello = page(pages, 'Hello')
  expect(<Hello name="Ada" />).toBeTruthy()
  // @ts-expect-error a misspelt prop is refused, as it is on the page itself
  expect(<Hello nam="Ada" />).toBeTruthy()
  // @ts-expect-error another export's props do not fit
  expect(<Hello n={1} />).toBeTruthy()
  // @ts-expect-error only a name the module exports
  expect(page(pages, 'Helo')).toBeTruthy()
})
