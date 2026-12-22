import { expect, test } from 'vitest'
import { leftOut } from './definitionsView'

test('what a built igloo lacks is said, sites before jobs', () => {
  expect(leftOut({ jobs_not_added: [{ name: 'Nightly', message: 'Your policies do not allow jobs.' }], sites_not_hosted: [{ name: 'pricing', message: 'That name is taken.' }] })).toEqual([
    'The site pricing was not hosted: That name is taken.',
    'The job Nightly was not added: Your policies do not allow jobs.',
  ])
  expect(leftOut(undefined)).toEqual([])
})
