import assert from 'node:assert/strict'
import { mkdtempSync, rmSync } from 'node:fs'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'

const { keep } = createRequire(import.meta.url)('./room.js')

/** An editor that opens and joins as told, and what it did. */
function editor(env, answers, works = true) {
  const did = []
  let session
  const enter = (what) => async () => {
    did.push(what)
    if (works) session = { leave: async () => did.push('leave'), dispose: () => (session = undefined) }
  }
  const look = keep({
    env,
    rooms: { createRoom: enter('create'), joinRoom: enter('join') },
    current: () => session,
    server: () => 'http://127.0.0.1:1',
    ask: async () => answers.shift(),
  })
  return { did, looks: async (n) => { for (let i = 0; i < n; i++) await look() } }
}

test('the owner’s editor shares while a guest may be in it', async () => {
  const e = editor({}, [false, true, true, undefined, false, false])
  await e.looks(6)
  assert.deepEqual(e.did, ['create', 'leave'], 'an agent that does not answer changes nothing')
})

test('a guest’s editor joins, and never shares', async () => {
  const e = editor({ IGLU_COLLAB_ROLE: 'watch' }, [false, true, true, false])
  await e.looks(4)
  assert.deepEqual(e.did, ['join'], 'the owner’s editor ends the session, not the guest’s')
})

test('it asks the agent, or the room’s own port', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'room-'))
  const asked = []
  let status = 200
  const answer = createServer((req, res) => {
    asked.push(req.url.replace(/\d+$/, 'N'))
    res.writeHead(status).end('{"share":true}')
  })
  const at = (where) => new Promise((done) => answer.listen(where, done))
  const looks = async (env) => {
    const did = []
    const rooms = { createRoom: async () => did.push('create'), joinRoom: async () => did.push('join') }
    await keep({ env, rooms, current: () => undefined, server: () => `http://127.0.0.1:${answer.address()?.port}` })()
    return did
  }
  try {
    await at(join(dir, 'agent.sock'))
    assert.deepEqual(await looks({ IGLU_AGENT_SOCKET: join(dir, 'agent.sock') }), ['create'])
    await new Promise((done) => answer.close(done))
    assert.deepEqual(await looks({ IGLU_AGENT_SOCKET: join(dir, 'agent.sock') }), [])
    await at(0)
    assert.deepEqual(await looks({ IGLU_COLLAB_ROLE: 'pair' }), ['join'])
    status = 404
    assert.deepEqual(await looks({ IGLU_COLLAB_ROLE: 'pair' }), [])
    assert.deepEqual(asked, ['/v1/collab?window=N', '/iglu/room', '/iglu/room'])
  } finally {
    answer.close()
    rmSync(dir, { recursive: true })
  }
})

test('support staff’s own editor shares nothing', async () => {
  const e = editor({ IGLU_SESSION_USER: 'x' }, [true, true])
  await e.looks(2)
  assert.deepEqual(e.did, [])
})

test('a server that is down is asked less and less', async () => {
  const e = editor({}, Array(100).fill(true), false)
  await e.looks(100)
  assert.ok(e.did.length > 3 && e.did.length < 9, `${e.did.length} tries in 100 looks`)
})
