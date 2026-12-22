import { strict as assert } from 'node:assert'
import { createServer } from 'node:http'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import type { EditorInfo } from '../src/info'
import { keepWorking, readIgloo, reportStep, testSource } from '../src/socket'
import { dataRows, hostingRows, iglooRows, jobRows, learnRows, pinWarnings, shouldWarn, snippetsOf, statusText, testText, namePortLink, renameSiteLink, hostedSites } from '../src/view'

const now = Date.parse('2026-12-20T12:00:00Z')
const info: EditorInfo = {
  igloo_id: 'ig-1', name: 'risk-model', status: 'running', template: 'python-data', template_version: '2026.12.1', template_update: '2026.12.2',
  apps: ['jupyterlab', 'vscode'], cores: 2, memory_mb: 4096, disk_gb: 20, idle_stop_at: '2026-12-20T12:25:00Z',
  links: { igloo: 'https://iglu.example/igloos/ig-1?source=editor', finish: 'f', settings: 's', save_points: 'p', help: 'help', host_port: 'h?action=host-port', rename_site: 'r?action=rename-site' },
  discoverable: [],
  sources: [], ports: [], sites: [], jobs: [], tutorials: [],
}

test('the status bar names the igloo and the idle stop', () => {
  assert.equal(statusText(info, now), 'risk-model · running · idle stop in 25 min')
  assert.equal(statusText({ ...info, idle_stop_at: undefined }, now), 'risk-model · running')
  assert.equal(statusText({ ...info, status: 'quarantined', idle_stop_at: undefined }, now), 'risk-model · under review')
})

test('the idle warning comes in the last ten minutes, once per stop time', () => {
  assert.equal(shouldWarn(info, now, undefined), false)
  const soon = now + 16 * 60_000
  assert.equal(shouldWarn(info, soon, undefined), true)
  assert.equal(shouldWarn(info, soon, info.idle_stop_at), false)
  assert.equal(shouldWarn(info, Date.parse(info.idle_stop_at!) + 1, undefined), false)
})

test('a repository whose pins are not allowed is warned about once', () => {
  assert.deepEqual(pinWarnings(info, new Set()), [])
  const fallbacks = [
    { dir: 'models', lang: 'python', pinned: '3.9', used: '3.12.8' },
    { dir: 'models', lang: 'node', pinned: '18', used: '22.1.0' },
  ]
  const [message, ...rest] = pinWarnings({ ...info, fallbacks }, new Set())
  assert.equal(rest.length, 0)
  assert.match(message, /^models: python 3\.9 is pinned but not allowed; 3\.12\.8 is used instead\. node 18/)
  assert.deepEqual(pinWarnings({ ...info, fallbacks }, new Set([message])), [])
})

test('the igloo panel shows apps, size and the update, and links into Iglu', () => {
  const rows = iglooRows(info)
  assert.equal(rows[0].description, 'JupyterLab, VS Code')
  assert.equal(rows[1].description, '2 cores · 4 GB memory · 20 GB disk')
  assert.equal(rows[2].description, 'python-data 2026.12.1 · 2026.12.2 available')
  assert.deepEqual(rows.filter((r) => r.command).map((r) => r.command!.id), ['iglu.finish', 'iglu.settings', 'iglu.savePoints'])
  assert.equal(iglooRows({ ...info, commands_recorded: true })[3].label, 'Commands recorded')
  assert.equal(iglooRows({ ...info, links: { ...info.links, downloads: 'd' } }).at(-1)!.command!.id, 'iglu.downloads')
})

test('empty panels say so, and sources carry their actions', () => {
  assert.equal(dataRows(info)[0].label, 'No data sources are attached to this igloo.')
  assert.equal(hostingRows(info)[0].label, 'Nothing is listening and the igloo has no sites.')
  const withSource = { ...info, sources: [{ slug: 'demo', name: 'demo', kind: 'postgres', environment: 'dev', mode: 'read', status: 'ok', env_vars: ['DEMO_URL'], snippets: { sql: 'select 1' } }] }
  assert.deepEqual(dataRows(withSource)[0], {
    label: 'demo', description: 'dev · read · ok', tooltip: 'postgres. Environment variables: DEMO_URL', context: 'iglu.source', command: { id: 'iglu.copySnippet', args: [0] }, icon: 'database',
  })
  const tutorials = learnRows({ ...info, tutorials: [{ id: 'a', title: 'Optional', required: false, done: true, url: 'u' }, { id: 'b', title: 'Required', required: true, done: false, url: 'v' }] })
  assert.deepEqual(tutorials.map((r) => r.label), ['Get started in your igloo', 'Required', 'Optional'])
  assert.deepEqual(tutorials[1].command, { id: 'iglu.openTutorial', args: [0] })
})

test('a job can be run from the panel, unless the agent is too old to say how', () => {
  const rows = jobRows({ ...info, jobs: [{ name: 'Nightly VaR', next_run: '2026-12-23T02:00:00Z', last_result: 'failed', run_url: 'https://iglu.example/r' }, { name: 'Old', last_result: '' }] }, () => 'tonight')
  assert.deepEqual(rows[0], { label: 'Nightly VaR', description: 'next tonight · last: failed', context: 'iglu.job', command: { id: 'iglu.runJob', args: [0] }, tooltip: 'Run now… (opens Iglu)', icon: 'clock' })
  assert.equal(rows[1].command, undefined)
})

test('a source offers its snippets by language', () => {
  assert.deepEqual(snippetsOf({ snippets: { cli: 'ls', python: 'import iglu_data' } }), [{ label: 'Python', code: 'import iglu_data' }, { label: 'Command line', code: 'ls' }])
})

test('ports can be named and unentitled sources asked for, each in Iglu', () => {
  const rows = hostingRows({ ...info, ports: [{ port: 8501, process: 'streamlit' }] })
  assert.equal(rows[0].context, 'iglu.port')
  assert.deepEqual(rows[0].command, { id: 'iglu.namePort', args: [0] })
  assert.equal(namePortLink(info, 8501), 'h?action=host-port&port=8501')
  assert.equal(renameSiteLink(info, 'my app'), 'r?action=rename-site&site=my%20app')
  const data = dataRows({ ...info, discoverable: [{ name: 'Risk', kind: 'postgres', environment: 'uat', url: 'u' }] })
  assert.deepEqual(data.map((r) => [r.label, r.command?.id]), [['No data sources are attached to this igloo.', undefined], ['Risk', 'iglu.requestAccess']])
})

test('the socket client reads the igloo and keeps it working', async () => {
  const path = join(mkdtempSync(join(tmpdir(), 'iglu-')), 'agent.sock')
  let ready = false
  let kept = 0
  let step = ''
  const server = createServer((req, res) => {
    if (req.method === 'GET' && req.url === '/v1/igloo') {
      res.writeHead(ready ? 200 : 503, { 'Content-Type': 'application/json' }).end(ready ? JSON.stringify(info) : '{"error":"not_ready"}')
    } else if (req.method === 'POST' && req.url === '/v1/keep-working') {
      kept++
      res.writeHead(204).end()
    } else if (req.method === 'POST' && req.url === '/v1/data-test') {
      req.resume()
      res.writeHead(200).end('{"ok":true,"check":"SELECT 1","detail":"","latency_ms":12}')
    } else if (req.method === 'POST' && req.url === '/v1/tutorial-event' && req.headers['content-type'] === 'application/json') {
      let body = ''
      req.on('data', (c) => (body += c))
      req.on('end', () => {
        step = body
        res.writeHead(JSON.parse(body).step === 'nope' ? 400 : 204).end()
      })
    } else res.writeHead(404).end()
  })
  await new Promise<void>((resolve) => server.listen(path, resolve))
  try {
    assert.equal(await readIgloo(path), undefined)
    ready = true
    assert.equal((await readIgloo(path))?.name, 'risk-model')
    await keepWorking(path)
    assert.equal(testText('demo', await testSource(path, 'demo')), 'demo: SELECT 1 worked in 12 ms.')
    assert.equal(kept, 1)
    await reportStep(path, 'git')
    assert.deepEqual(JSON.parse(step), { walkthrough: 'vscode-start', step: 'git' })
    await assert.rejects(reportStep(path, 'nope'))
    await assert.rejects(readIgloo(join(tmpdir(), 'no-such-agent.sock')))
  } finally {
    server.close()
  }
})

test('the status bar links back to the hosted sites, when there are any', () => {
  assert.equal(hostedSites(info), undefined)
  const two = { ...info, sites: [{ name: 'a', state: 'live', url: 'u' }, { name: 'b', state: 'asleep', url: 'v' }] }
  assert.deepEqual(hostedSites(two), { text: 'Hosted sites (2)', url: 'https://iglu.example/igloos/ig-1?tab=hosting&source=editor' })
})
