import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'

const require = createRequire(import.meta.url)
/** The guard as an editor loads it: the owner's, or a guest's with that role. */
function guard(role) {
  if (role) process.env.IGLU_COLLAB_ROLE = role
  else delete process.env.IGLU_COLLAB_ROLE
  delete require.cache[require.resolve('./guard.js')]
  return require('./guard.js')
}
const people = new Map([
  ['owner', { email: 'owner' }],
  ['anna', { email: 'pair' }],
  ['ben', { email: 'watch' }],
])
const asks = (g, from, method, params = [], { owner, encrypted = true } = {}) => g.may({ peers: people, owner }, from, method, params, encrypted)
const update = [new Uint8Array([2, 1, 1])]
const step1 = [new Uint8Array([0, 1, 0])]

test('someone who watches cannot change anything', () => {
  for (const g of [guard(), guard('pair')]) {
    for (const m of ['fileSystem/writeFile', 'fileSystem/mkdir', 'fileSystem/delete', 'fileSystem/rename']) {
      assert.equal(asks(g, 'ben', m), false, m)
      assert.equal(asks(g, 'anna', m), true, m)
    }
    for (const m of ['sync/dataUpdate', 'sync/dataNotify']) {
      assert.equal(asks(g, 'ben', m, update), false, m)
      assert.equal(asks(g, 'ben', m, [new Uint8Array([1, 1, 1])]), false, `${m} with changes in the answer`)
      assert.equal(asks(g, 'ben', m, []), false, `${m} with nothing`)
      assert.equal(asks(g, 'ben', m, step1), true, `${m} asking for the state`)
      assert.equal(asks(g, 'anna', m, update), true, m)
    }
    assert.equal(asks(g, 'ben', 'fileSystem/readFile'), true)
  }
})

test('nobody types into the owner’s terminal, or speaks for the owner or the server', () => {
  const g = guard()
  for (const m of ['terminal/input', 'terminal/viewResize', 'room/permissionsUpdated', 'peer/init', 'room/joined', 'peer/join', 'terminal/output', 'something/new',
    'editor/createDiff', 'editor/closeProposal']) // an AI agent's proposals, which open any path
    for (const from of ['anna', 'ben', 'stranger']) assert.equal(asks(g, from, m, step1), false, `${from} ${m}`)
  assert.equal(asks(g, '', 'room/joined', [], { encrypted: false }), true)
  assert.equal(asks(g, '', 'fileSystem/writeFile', [], { encrypted: false }), false)
  assert.equal(asks(g, 'stranger', 'fileSystem/writeFile'), false)
})

test('a guest’s editor listens to the owner’s, and one that watches stays read-only', () => {
  const owner = 'owner'
  const init = [{ permissions: { readonly: false } }]
  assert.equal(asks(guard('pair'), 'owner', 'peer/init', init, { owner }), true)
  assert.equal(init[0].permissions.readonly, false)
  assert.equal(asks(guard('watch'), 'owner', 'peer/init', init, { owner }), true)
  assert.equal(init[0].permissions.readonly, true)
  const later = [{ readonly: false }]
  assert.equal(asks(guard('watch'), 'owner', 'room/permissionsUpdated', later, { owner }), true)
  assert.equal(later[0].readonly, true)
  assert.equal(asks(guard('pair'), 'anna', 'peer/init', init, { owner }), false)
  assert.equal(asks(guard('pair'), 'owner', 'terminal/input', [], { owner }), false)
})

test('the owner’s editor shares its workspace and nothing hidden or outside it', () => {
  const dir = mkdtempSync(join(tmpdir(), 'guard-'))
  try {
    mkdirSync(join(dir, 'work/repo/.git'), { recursive: true })
    mkdirSync(join(dir, 'work/keys'))
    for (const f of ['work/repo/app.py', 'work/repo/.git/config', 'work/repo/.env.local', 'work/keys/id_rsa', 'work/repo/server.PEM', 'secret.txt']) writeFileSync(join(dir, f), 'x')
    symlinkSync(join(dir, 'secret.txt'), join(dir, 'work/repo/out.txt'))
    symlinkSync('.env.local', join(dir, 'work/repo/sample.txt'))
    symlinkSync('app.py', join(dir, 'work/repo/main.py'))
    symlinkSync(dir, join(dir, 'work/up'))
    writeFileSync(join(dir, 'rules.json'), JSON.stringify({ hidden: ['*.pem', 'id_*', 'repo/private*'] }))
    const g = guard()
    g.rules = join(dir, 'rules.json')
    g.folders = () => [{ name: 'work', uri: { fsPath: join(dir, 'work') } }]
    for (const p of ['work', 'work/repo', 'work/repo/app.py', 'work/repo/new/file.py', 'work/repo/main.py']) assert.equal(g.shared(p), true, p)
    for (const p of [
      'work/repo/.git', 'work/repo/.git/config', 'work/repo/.env.local', 'work/repo/.env', 'work/keys/id_rsa', 'work/repo/server.PEM', 'work/repo/private-notes',
      'work/../secret.txt', 'work/repo/out.txt', 'work/repo/sample.txt', 'work/up/secret.txt', 'work/up/new.txt', 'work/repo//app.py', 'other/app.py', '',
    ])
      assert.equal(g.shared(p), false, p)
    const unread = guard()
    unread.folders = g.folders
    unread.rules = join(dir, 'missing.json')
    assert.equal(unread.shared('work/repo/app.py'), false, 'without the rules nothing is shared')
  } finally {
    rmSync(dir, { recursive: true })
  }
})

test('patterns work as in the server’s list', () => {
  const { matcher } = guard()
  for (const [glob, name, want] of [
    ['*.pem', 'a.pem', true],
    ['*.pem', 'a.pemx', false],
    ['*secret', '.mysecret', true],
    ['id_?sa', 'id_rsa', true],
    ['a.b', 'axb', false],
    ['[a-c]*', 'bee', true],
    ['[^a-c]*', 'bee', false],
    ['a\\*', 'a*', true],
    ['a\\*', 'ab', false],
    ['*', 'a/b', false],
    ['(x)+', '(x)+', true],
    ['[a', 'anything', true],
  ])
    assert.equal(matcher(glob).test(name), want, `${glob} on ${name}`)
})
