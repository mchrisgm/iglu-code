import { request } from 'node:http'
import type { EditorInfo } from './info'

/** Calls the agent's socket. Rejects when the agent is not there, as before the igloo has started. */
function call(socketPath: string, method: 'GET' | 'POST', path: string): Promise<{ status: number; body: string }> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath, method, path, timeout: 5000 }, (res) => {
      let body = ''
      res.setEncoding('utf8')
      res.on('data', (chunk: string) => {
        body += chunk
        if (body.length > 1 << 20) req.destroy(new Error('the answer is too large'))
      })
      res.on('end', () => resolve({ status: res.statusCode ?? 0, body }))
    })
    req.on('timeout', () => req.destroy(new Error('the agent did not answer')))
    req.on('error', reject)
    req.end()
  })
}

/** The igloo as the agent knows it, or undefined until Iglu has told it. */
export async function readIgloo(socketPath: string): Promise<EditorInfo | undefined> {
  const res = await call(socketPath, 'GET', '/v1/igloo')
  if (res.status === 503) return undefined
  if (res.status !== 200) throw new Error(`the agent answered ${res.status}`)
  return JSON.parse(res.body) as EditorInfo
}

/** Counts as use of the igloo, so its idle stop moves. */
export async function keepWorking(socketPath: string): Promise<void> {
  const res = await call(socketPath, 'POST', '/v1/keep-working')
  if (res.status !== 204) throw new Error(`the agent answered ${res.status}`)
}
