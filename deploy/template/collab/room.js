'use strict'
// Opens and joins the shared editor by itself (spec §12.19), so nobody passes
// a code around: the owner's editor shares while the agent says that a guest
// may be in it (the newest window, if there are more), and a guest's joins
// whenever the owner's is open. Goes into
// the extension at the template build (patch.mjs), beside guard.js.
const http = require('node:http')

/** Asks and gives the answer's body, or undefined for anything but a yes. */
const ask = (where) =>
  new Promise((done) => {
    http
      .get(where, (res) => {
        let body = ''
        res.on('data', (d) => (body += d))
        res.on('end', () => done(res.statusCode < 300 ? body || '{}' : undefined))
        res.on('error', () => done(undefined))
      })
      .setTimeout(5000, function () { this.destroy() })
      .on('error', () => done(undefined))
  })

/** When this window opened. */
const opened = Date.now()

/** Whether this editor should be in the room now. */
const wanted = async (env, server) => {
  if (env.IGLU_COLLAB_ROLE) return (await ask(new URL('/iglu/room', server()))) !== undefined
  const body = await ask({ socketPath: env.IGLU_AGENT_SOCKET || '/run/iglu/agent.sock', path: `/v1/collab?window=${opened}` })
  return body === undefined ? undefined : JSON.parse(body).share === true
}

/**
 * Keeps this editor in the room, or out of it. `rooms` is the extension's
 * room service and `current` gives the session this editor is in. Returns
 * what one look does, for the tests.
 */
exports.keep = ({ rooms, current, server, env = process.env, ask: want = wanted }) => {
  const guest = !!env.IGLU_COLLAB_ROLE
  let wait = 0 // looks left out after a failure, so a server that is down is not asked every time
  let failures = 0
  return async () => {
    if (env.IGLU_SESSION_USER) return // support staff's own editor shares nothing
    if (wait > 0) return void wait--
    const now = current()
    const should = await want(env, server)
    if (!guest && now && should === false) {
      await now.leave()
      now.dispose()
    } else if (!now && should) {
      await (guest ? rooms.joinRoom('iglu') : rooms.createRoom())
      // Joining opens the owner's folder, which starts this extension anew.
      failures = current() ? 0 : failures + 1
      wait = current() ? 0 : Math.min(2 ** failures, 24)
    }
  }
}

exports.start = (context, rooms, current, server) => {
  const look = exports.keep({ rooms, current, server })
  let looking = false
  const timer = setInterval(() => {
    if (looking) return
    looking = true
    look().catch((e) => console.error('iglu: the shared editor', e)).finally(() => (looking = false))
  }, 5000)
  context.subscriptions.push({ dispose: () => clearInterval(timer) })
}
