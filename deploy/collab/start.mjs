// Starts the Open Collaboration server. Without a key of its own it would take
// one that anybody can read in its source, so then it does not start.
if ((process.env.OCT_JWT_PRIVATE_KEY ?? '').length < 32) {
  console.error('IGLU_COLLAB_KEY must be set, to at least 32 characters, and be the same as Iglu has (make one with: openssl rand -hex 32).')
  process.exit(1)
}
process.argv.push('--hostname=127.0.0.1')
// lib and not bundle, which carries older copies of what package-lock.json pins.
await import('./node_modules/open-collaboration-server/lib/app.js')
