import { createHash, randomBytes } from 'node:crypto'
import type { APIRequestContext, Page } from '@playwright/test'
import { expect } from './helpers'

type Answer = { result?: { tools?: { name: string }[]; isError?: boolean; content?: { text: string }[]; instructions?: string }; error?: { message: string } }

/** An assistant as Iglu meets one: it knows the address alone (extension spec §50 and §51). */
export class Assistant {
  private readonly verifier = randomBytes(32).toString('base64url')
  private token = ''
  private asked = 0
  private client = ''
  // Nothing listens here: the test reads the answer off the address the browser goes to.
  private readonly back = 'http://127.0.0.1:4719/callback'
  constructor(
    private readonly request: APIRequestContext,
    private readonly name: string,
  ) {}

  /** Finds the sign-in from the 401 on, registers, and gives the address to open in the browser. */
  async start(): Promise<string> {
    const refused = await this.request.post('/mcp', { data: { jsonrpc: '2.0', id: 0, method: 'ping' } })
    expect(refused.status()).toBe(401)
    const resource = (await (await this.request.get(/resource_metadata="([^"]+)"/.exec(refused.headers()['www-authenticate'])![1])).json()) as { authorization_servers: string[] }
    const server = (await (await this.request.get(`${resource.authorization_servers[0]}/.well-known/oauth-authorization-server`)).json()) as Record<string, string>
    const registered = await this.request.post(server.registration_endpoint, { data: { client_name: this.name, redirect_uris: [this.back] } })
    expect(registered.status()).toBe(201)
    this.client = ((await registered.json()) as { client_id: string }).client_id
    return `${server.authorization_endpoint}?${new URLSearchParams({
      response_type: 'code',
      client_id: this.client,
      redirect_uri: this.back,
      code_challenge: createHash('sha256').update(this.verifier).digest('base64url'),
      code_challenge_method: 'S256',
      state: 'e2e',
    })}`
  }

  /** What the browser brings back once the person has decided. Waits until it is there: an arrival cuts off the next page.goto. */
  answer = (page: Page) => page.waitForURL((url) => url.href.startsWith(this.back)).then(() => new URL(page.url()).searchParams)

  async finish(answer: URLSearchParams) {
    expect(answer.get('state')).toBe('e2e')
    const traded = await this.request.post('/api/oauth/token', {
      form: { grant_type: 'authorization_code', code: answer.get('code') ?? '', client_id: this.client, redirect_uri: this.back, code_verifier: this.verifier },
    })
    expect(traded.status(), await traded.text()).toBe(200)
    this.token = ((await traded.json()) as { access_token: string }).access_token
  }

  use(key: string) {
    this.token = key
  }

  async ask(method: string, params: unknown = {}): Promise<{ status: number; body: Answer }> {
    const res = await this.request.post('/mcp', {
      headers: { Authorization: `Bearer ${this.token}`, Accept: 'application/json, text/event-stream', 'MCP-Protocol-Version': '2025-06-18' },
      data: { jsonrpc: '2.0', id: ++this.asked, method, params },
      timeout: 60_000,
    })
    const text = await res.text()
    const line = text.split('\n').find((l) => l.startsWith('data:'))
    return { status: res.status(), body: res.ok() ? (JSON.parse(line ? line.slice(5) : text) as Answer) : {} }
  }

  async call(name: string, args: Record<string, unknown> = {}): Promise<Record<string, unknown>> {
    const { status, body } = await this.ask('tools/call', { name, arguments: args })
    expect(status).toBe(200)
    const text = body.result?.content?.[0].text ?? ''
    expect(body.result?.isError ?? false, `${name}: ${text || body.error?.message}`).toBe(false)
    return JSON.parse(text) as Record<string, unknown>
  }
}
