/** What the igloo's agent serves on its socket (GET /v1/igloo, spec §12.20; Go: agentapi.EditorInfo). */
export type EditorInfo = {
  igloo_id: string
  name: string
  status?: string
  template: string
  template_version: string
  template_update?: string
  apps: string[]
  cores: number
  memory_mb: number
  disk_gb: number
  idle_stop_at?: string
  /** report is absent from an older Iglu. */
  links: { igloo: string; finish: string; settings: string; save_points: string; help: string; host_port: string; rename_site: string; downloads?: string; report?: string }
  sources: Source[]
  discoverable: { name: string; kind: string; environment: string; url: string }[]
  ports: { port: number; process: string }[]
  sites: { name: string; state: string; url: string }[]
  /** run_url asks in the browser whether to run it; absent from older agents. */
  jobs: { name: string; next_run?: string; last_result: string; run_url?: string }[]
  tutorials: { id: string; title: string; required: boolean; done: boolean; url: string }[]
  /** Pins an allowed version stands in for; absent from older agents. */
  fallbacks?: { dir: string; lang: string; pinned: string; used: string }[]
  /** The commands typed in the igloo's terminals are recorded (spec §12.13); absent when they are not. */
  commands_recorded?: boolean
}

export type Source = {
  slug: string
  name: string
  kind: string
  environment: string
  mode: string
  status: string
  env_vars: string[]
  snippets: Record<string, string>
}

/** The agent's socket (Go: agentapi.SocketPath and, on Windows, EditorPipe). IGLU_AGENT_SOCKET moves it, as for the other clients. */
export const socketPath = process.env.IGLU_AGENT_SOCKET || (process.platform === 'win32' ? '\\\\.\\pipe\\iglu-agent' : '/run/iglu/agent.sock')
