'use strict'
// Who may do what while people work together in VS Code (spec §12.19).
//
// Open Collaboration Tools trusts everyone in a session alike: whoever is in
// it may change files and read whatever a path leads to. Iglu decides per
// person, so each editor runs what others send it past this file first. It
// goes into the extension at the template build (patch.mjs).
//
// The collaboration server stamps who sent a message and passes on only
// encrypted ones between people, so a message that came unencrypted is the
// server's own, and what the server says about a person (their role, in the
// email field of the pass Iglu signed) can be relied on.
const fs = require('node:fs')
const path = require('node:path')

const fromServer = new Set(['room/joined', 'room/left', 'room/closed', 'peer/join', 'peer/info'])
const fromOwner = new Set([
  'room/permissionsUpdated', 'peer/init', 'fileSystem/change',
  'terminal/opened', 'terminal/updated', 'terminal/closed', 'terminal/output',
])
// An AI agent's proposals (editor/createDiff) are left out: they open any path.
const fromPair = new Set(['fileSystem/writeFile', 'fileSystem/mkdir', 'fileSystem/delete', 'fileSystem/rename'])
// Typing into the owner's terminal is left out for everyone: a guest who may
// use one has their own, recorded under their name.
const fromAnyone = new Set([
  'fileSystem/stat', 'fileSystem/readDir', 'fileSystem/readFile', 'editor/open', 'editor/close',
  'sync/dataUpdate', 'sync/dataNotify', 'sync/awarenessUpdate', 'sync/awarenessNotify', 'sync/awarenessQuery',
  'terminal/list', 'terminal/subscribe', 'terminal/unsubscribe',
  'chat/message', 'chat/directMessage', 'chat/isWriting',
])

/** This editor's own role: 'pair' or 'watch' in a guest's, unset in the owner's. */
const own = process.env.IGLU_COLLAB_ROLE

/**
 * Whether whoever sent a message may. `peers` are the people the connection
 * knows, `owner` is the owner's id on a guest's connection.
 */
function may({ peers, owner }, origin, method, params, encrypted) {
  if (!encrypted) return fromServer.has(method) || method === 'peer/init'
  if (own && origin === owner) {
    // Someone who watches gets a read-only workspace, whatever the owner's editor says.
    const permissions = method === 'peer/init' ? params[0]?.permissions : method === 'room/permissionsUpdated' ? params[0] : undefined
    if (permissions && own === 'watch') permissions.readonly = true
    return fromOwner.has(method) || fromPair.has(method) || fromAnyone.has(method)
  }
  if (peers.get(origin)?.email === 'pair') return fromPair.has(method) || fromAnyone.has(method)
  // The first byte says what a document update holds; 0 only asks for the others' state.
  return fromAnyone.has(method) && (!method.startsWith('sync/data') || params[0]?.[0] === 0)
}

/** The owner's workspace folders. */
exports.folders = () => require('vscode').workspace.workspaceFolders ?? []
/** What the agent says stays hidden: names and patterns, as for read-only shares. */
exports.rules = '/etc/iglu/collab.json'

/** A Go path.Match pattern as a regular expression; one nobody can read matches everything. */
function matcher(glob) {
  try {
    return new RegExp(
      '^' +
        glob.replace(/\\(.)|\[(\^?)((?:\\.|[^\]\\])+)\]|([*?])|[.+^${}()|\]\\/]/gs, (all, escaped, not, set, any) =>
          escaped ? escaped.replace(/\W/, '\\$&') : set ? `[${not ? '^' : ''}${set.replace(/[[^]/g, '\\$&')}]` : any ? (any === '*' ? '[^/]*' : '[^/]') : `\\${all}`,
        ) +
        '$',
      'su',
    )
  } catch {
    return /^/
  }
}

let read = 0
let globs
function hidden(parts) {
  if (!globs || Date.now() - read > 5000) {
    globs = JSON.parse(fs.readFileSync(exports.rules, 'utf8')).hidden.map((g) => [g.includes('/'), matcher(g.toLowerCase().replace(/^\/+|\/+$/g, ''))])
    read = Date.now()
  }
  return parts.some((part, i) => {
    const name = part.toLowerCase()
    return name.endsWith('.git') || name.startsWith('.env') || globs.some(([whole, g]) => g.test(whole ? parts.slice(0, i + 1).join('/').toLowerCase() : name))
  })
}

/** The path with every link followed; for one that does not exist yet, its folder's. */
function real(file) {
  try {
    return fs.realpathSync(file)
  } catch (e) {
    if (e.code !== 'ENOENT') throw e
    return path.join(real(path.dirname(file)), path.basename(file))
  }
}

/**
 * Whether the owner's editor shares a path ("folder/file"): one of its
 * workspace's files, not hidden, and the same of where its links lead.
 */
function shared(name) {
  if (own) return true
  try {
    const [first, ...rest] = name.split('/')
    if (rest.some((p) => p === '' || p === '.' || p === '..' || p.includes('\0'))) return false
    const folder = exports.folders().find((f) => f.name === first)
    if (!folder || hidden(rest)) return false
    const root = fs.realpathSync(folder.uri.fsPath)
    const inside = path.relative(root, real(path.join(root, ...rest)))
    return inside === '' || (!path.isAbsolute(inside) && !/^\.\.(\/|$)/.test(inside) && !hidden(inside.split('/')))
  } catch {
    return false // the rules or the path cannot be read
  }
}

Object.assign(exports, { may, shared, matcher })
