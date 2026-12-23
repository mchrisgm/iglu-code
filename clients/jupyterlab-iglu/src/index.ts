import { JupyterFrontEnd, JupyterFrontEndPlugin } from '@jupyterlab/application'
import { ICommandPalette, InputDialog, Notification } from '@jupyterlab/apputils'
import { INotebookTracker, NotebookActions } from '@jupyterlab/notebook'
import { ServerConnection } from '@jupyterlab/services'
import { IStatusBar } from '@jupyterlab/statusbar'
import { LabIcon } from '@jupyterlab/ui-components'
import { Signal } from '@lumino/signaling'
import { Widget } from '@lumino/widgets'
import { appsText, idleText, namePortLink, recorded, renameSiteLink, shouldWarn, sizeText, snippetsOf, stateText, templateText, type EditorInfo } from './view'

const igluIcon = new LabIcon({
  name: 'jupyterlab-iglu:igloo',
  svgstr:
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="16" height="16"><g fill="none" class="jp-icon3" stroke="#616161" stroke-width="1.6" stroke-linejoin="round"><path d="M2 19h20M4 19a8 8 0 0 1 16 0"/><path d="M9.5 19v-3.2a2.5 2.5 0 0 1 5 0V19M5.2 14h3.6M15.2 14h3.6M8 9.8l1.6 2M16 9.8l-1.6 2M12 11V8"/></g></svg>',
})

/** How often the sidebar asks again. */
const every = 30_000

const settings = ServerConnection.makeSettings()
const url = (path: string) => `${settings.baseUrl.replace(/\/$/, '')}/iglu/${path}`

/** The igloo from the server extension, or undefined while Iglu has not told the agent yet. */
async function readIgloo(): Promise<EditorInfo | undefined> {
  const res = await ServerConnection.makeRequest(url('igloo'), {}, settings)
  if (res.status === 503) return undefined
  if (!res.ok) throw new Error(`the server answered ${res.status}`)
  return (await res.json()) as EditorInfo
}

async function keepWorking(): Promise<void> {
  const res = await ServerConnection.makeRequest(url('keep-working'), { method: 'POST' }, settings)
  if (!res.ok) throw new Error(`the server answered ${res.status}`)
}

async function testSource(s: { slug: string; name: string }): Promise<void> {
  const note = Notification.info(`Testing ${s.name}…`, { autoClose: false })
  try {
    const res = await ServerConnection.makeRequest(url('data-test'), { method: 'POST', body: JSON.stringify({ source: s.slug }) }, settings)
    if (!res.ok) throw new Error(`the server answered ${res.status}`)
    const t = (await res.json()) as { ok: boolean; check: string; detail: string; latency_ms: number }
    if (t.ok) Notification.success(`${s.name}: ${t.check} worked in ${t.latency_ms} ms.`, { autoClose: 8000 })
    else Notification.error(`${s.name}: the test failed. ${t.detail}`)
  } catch {
    Notification.error(`Iglu could not test ${s.name}. Try it from a terminal in the igloo.`)
  } finally {
    Notification.dismiss(note)
  }
}

/** Builds an element; text always goes in as text, never as markup. */
function el<K extends keyof HTMLElementTagNameMap>(tag: K, props: Partial<HTMLElementTagNameMap[K]> & { className?: string } = {}, ...children: (Node | string)[]) {
  const node = Object.assign(document.createElement(tag), props)
  node.append(...children)
  return node
}

/** Opens a deep link into Iglu: the action runs there, under the person's own session. */
const openLink = (href: string) => window.open(href, '_blank', 'noopener,noreferrer')

const button = (label: string, onClick: () => void, title?: string) => el('button', { className: 'jp-Button jp-mod-styled iglu-Button', type: 'button', onclick: onClick, title: title ?? '' }, label)

const section = (title: string, ...body: Node[]) => el('section', { className: 'iglu-Section' }, el('h3', {}, title), ...body)

const empty = (text: string) => el('p', { className: 'iglu-Empty' }, text)

const facts = (pairs: [string, string][]) =>
  el('dl', { className: 'iglu-Facts' }, ...pairs.flatMap(([k, v]) => [el('dt', {}, k), el('dd', {}, v)]))

/** Copy snippet: asks which language when the source has several. */
async function copySnippet(s: { name: string; snippets: Record<string, string> }): Promise<void> {
  const all = snippetsOf(s)
  let code: string | undefined = all[0]?.code
  if (all.length > 1) {
    const picked = await InputDialog.getItem({ title: `Copy a snippet for ${s.name} in which language?`, items: all.map((x) => x.label) })
    code = picked.button.accept ? all.find((x) => x.label === picked.value)?.code : undefined
  }
  if (code) await navigator.clipboard.writeText(code)
}

/** The Iglu sidebar (spec §12.20): the same panels as the VS Code extension. */
class Sidebar extends Widget {
  info: EditorInfo | undefined
  /** Fires after each answer from Iglu. */
  readonly told = new Signal<this, void>(this)
  constructor(
    private readonly insert: (code: string) => void,
    private readonly shortcuts: () => void,
  ) {
    super()
    this.id = 'iglu-sidebar'
    this.title.icon = igluIcon
    this.title.caption = 'Iglu'
    this.addClass('iglu-Sidebar')
    this.node.setAttribute('role', 'region')
    this.node.setAttribute('aria-label', 'Iglu')
  }

  /** Draws the panel again, leaving the keyboard on the control it was on. */
  render() {
    const controls = () => Array.from(this.node.querySelectorAll<HTMLElement>('button, a'))
    const at = controls().indexOf(document.activeElement as HTMLElement)
    this.draw()
    if (at >= 0) controls()[at]?.focus({ preventScroll: true })
  }

  private draw() {
    const i = this.info
    if (!i) {
      this.node.replaceChildren(el('h2', {}, 'Iglu'), empty('Iglu can’t be reached from JupyterLab yet. It appears here once the igloo has started.'))
      return
    }
    const idle = [stateText(i), idleText(i, Date.now())].filter(Boolean).join(' · ')
    this.node.replaceChildren(
      el('h2', {}, i.name),
      ...(idle ? [el('p', { className: 'iglu-Idle' }, idle)] : []),
      ...(i.commands_recorded ? [el('p', { className: 'iglu-Recorded' }, recorded.tip)] : []),
      section(
        'Igloo',
        facts([
          ['Apps', appsText(i)],
          ['Size', sizeText(i)],
          ['Template', templateText(i)],
        ]),
        el(
          'div',
          { className: 'iglu-Actions' },
          button('Finish…', () => openLink(i.links.finish), 'Save the igloo and stop it, in Iglu'),
          button('Settings', () => openLink(i.links.settings)),
          button('Save points', () => openLink(i.links.save_points)),
          ...(i.links.downloads ? [button('Downloads', () => openLink(i.links.downloads!), 'Take files out of the igloo, in Iglu')] : []),
        ),
      ),
      section(
        'Data',
        ...(i.sources.length === 0
          ? [empty('No data sources are attached to this igloo.')]
          : [
              el(
                'ul',
                { className: 'iglu-List' },
                ...i.sources.map((s) =>
                  el(
                    'li',
                    {},
                    el('span', { className: 'iglu-Name' }, s.name),
                    el('span', { className: 'iglu-Meta' }, `${s.environment} · ${s.mode} · ${s.status}`),
                    el(
                      'div',
                      { className: 'iglu-Actions' },
                      ...(s.snippets.python ? [button('Insert snippet', () => this.insert(s.snippets.python), `Add a cell that reads ${s.name} with iglu_data`)] : []),
                      ...(snippetsOf(s).length > 0 ? [button('Copy snippet', () => void copySnippet(s), `Copy ${s.name} code in Python, R or SQL`)] : []),
                      ...(s.status === 'attached' ? [button('Test connection', () => void testSource(s), `Test ${s.name} from this igloo`)] : []),
                      button('Copy variable names', () => void navigator.clipboard.writeText(s.env_vars.join('\n'))),
                    ),
                  ),
                ),
              ),
            ]),
      ),
      ...((i.discoverable ?? []).length === 0
        ? []
        : [
            section(
              'Request access',
              el(
                'ul',
                { className: 'iglu-List' },
                ...i.discoverable.map((s) =>
                  el('li', {}, el('span', { className: 'iglu-Name' }, s.name), el('span', { className: 'iglu-Meta' }, s.environment), el('div', { className: 'iglu-Actions' }, button('Request access', () => openLink(s.url), `Ask for ${s.name} in Iglu`))),
                ),
              ),
            ),
          ]),
      section(
        'Hosting',
        ...(i.ports.length + i.sites.length === 0
          ? [empty('Nothing is listening and the igloo has no sites.')]
          : [
              el(
                'ul',
                { className: 'iglu-List' },
                ...i.ports.map((p) =>
                  el('li', {}, el('span', { className: 'iglu-Name' }, `Port ${p.port}`), el('span', { className: 'iglu-Meta' }, p.process), el('div', { className: 'iglu-Actions' }, button('Name this port…', () => openLink(namePortLink(i, p.port)), `Name port ${p.port} in Iglu`))),
                ),
                ...i.sites.map((s) =>
                  el('li', {}, s.url.startsWith('https://') ? el('a', { href: s.url, target: '_blank', rel: 'noopener noreferrer', className: 'iglu-Name' }, s.name) : el('span', { className: 'iglu-Name' }, s.name), el('span', { className: 'iglu-Meta' }, s.state), el('div', { className: 'iglu-Actions' }, button('Rename…', () => openLink(renameSiteLink(i, s.name)), `Rename ${s.name} in Iglu`))),
                ),
              ),
            ]),
      ),
      section(
        'Jobs',
        ...(i.jobs.length === 0
          ? [empty('This igloo has no jobs.')]
          : [
              el(
                'ul',
                { className: 'iglu-List' },
                ...i.jobs.map((j) =>
                  el(
                    'li',
                    {},
                    el('span', { className: 'iglu-Name' }, j.name),
                    el('span', { className: 'iglu-Meta' }, [j.next_run && `next ${new Date(j.next_run).toLocaleString()}`, j.last_result && `last: ${j.last_result}`].filter(Boolean).join(' · ')),
                    ...(j.run_url?.startsWith('https://') ? [el('div', { className: 'iglu-Actions' }, button('Run now…', () => openLink(j.run_url!), `Run ${j.name}, in Iglu`))] : []),
                  ),
                ),
              ),
            ]),
      ),
      section(
        'Learn',
        ...(i.tutorials.length === 0
          ? [empty('The tutorial notebooks are in ~/tutorials.')]
          : [el('ul', { className: 'iglu-List' }, ...[...i.tutorials].sort((a, b) => Number(b.required) - Number(a.required)).map((t) => el('li', {}, t.url.startsWith('https://') ? el('a', { href: t.url, target: '_blank', rel: 'noopener noreferrer', className: 'iglu-Name' }, t.title) : el('span', { className: 'iglu-Name' }, t.title), el('span', { className: 'iglu-Meta' }, [t.required && 'required', t.done && 'done'].filter(Boolean).join(' · ')))))]),
      ),
      section(
        'Help',
        el(
          'div',
          { className: 'iglu-Actions' },
          button('Help', () => openLink(i.links.help), 'Open Iglu’s help'),
          ...(i.links.report ? [button('Report a problem', () => openLink(i.links.report!))] : []),
          button('Keyboard shortcuts', this.shortcuts),
          button('Open the igloo in Iglu', () => openLink(i.links.igloo)),
        ),
      ),
    )
  }
}

const plugin: JupyterFrontEndPlugin<void> = {
  id: 'jupyterlab-iglu:plugin',
  description: 'Iglu inside JupyterLab: the igloo, data snippets and the idle-stop warning.',
  autoStart: true,
  optional: [INotebookTracker, ICommandPalette, IStatusBar],
  activate: (app: JupyterFrontEnd, notebooks: INotebookTracker | null, palette: ICommandPalette | null, statusBar: IStatusBar | null) => {
    const insert = (code: string) => {
      const panel = notebooks?.currentWidget
      if (!panel) {
        void navigator.clipboard.writeText(code)
        Notification.info('No notebook is open, so the snippet was copied.', { autoClose: 5000 })
        return
      }
      NotebookActions.insertBelow(panel.content)
      const cell = panel.content.activeCell
      if (cell) cell.model.sharedModel.setSource(code)
    }
    const sidebar = new Sidebar(insert, () => void app.commands.execute('settingeditor:open', { query: 'Keyboard Shortcuts' }))
    app.shell.add(sidebar, 'left', { rank: 900 })
    const recordedItem = new Widget({ node: el('span', { className: 'iglu-StatusItem', title: recorded.tip }, recorded.text) })
    statusBar?.registerStatusItem('jupyterlab-iglu:recorded', { item: recordedItem, align: 'left', rank: 900, isActive: () => sidebar.info?.commands_recorded === true, activeStateChanged: sidebar.told })

    app.commands.addCommand('iglu:insert-snippet', {
      label: 'Iglu: Insert data snippet',
      execute: async () => {
        const sources = (sidebar.info?.sources ?? []).filter((s) => s.snippets.python)
        if (sources.length === 0) return void Notification.info('No data sources are attached to this igloo.', { autoClose: 5000 })
        const picked = await InputDialog.getItem({ title: 'Insert a snippet for which data source?', items: sources.map((s) => s.name) })
        const s = sources.find((x) => x.name === picked.value)
        if (picked.button.accept && s) insert(s.snippets.python)
      },
    })
    app.commands.addCommand('iglu:name-port', {
      label: 'Iglu: Name this port',
      execute: async () => {
        const i = sidebar.info
        if (!i || i.ports.length === 0) return void Notification.info('Nothing is listening in the igloo.', { autoClose: 5000 })
        const items = i.ports.map((p) => `${p.port} ${p.process}`.trim())
        const picked = await InputDialog.getItem({ title: 'Name which port?', items })
        const p = i.ports[items.indexOf(picked.value ?? '')]
        if (picked.button.accept && p) openLink(namePortLink(i, p.port))
      },
    })
    app.commands.addCommand('iglu:keep-working', {
      label: 'Iglu: Keep working',
      execute: () => keepWorking().catch(() => Notification.error('Iglu could not be told. Open the igloo in Iglu to keep it running.')),
    })
    palette?.addItem({ command: 'iglu:insert-snippet', category: 'Iglu' })
    palette?.addItem({ command: 'iglu:keep-working', category: 'Iglu' })
    palette?.addItem({ command: 'iglu:name-port', category: 'Iglu' })

    let warnedFor: string | undefined
    const refresh = async () => {
      try {
        sidebar.info = await readIgloo()
      } catch {
        sidebar.info = undefined
      }
      sidebar.render()
      sidebar.told.emit()
      const i = sidebar.info
      if (i && shouldWarn(i, Date.now(), warnedFor)) {
        warnedFor = i.idle_stop_at
        Notification.warning(`${i.name} stops soon because nobody has used it for a while. Iglu saves it first.`, {
          autoClose: false,
          actions: [{ label: 'Keep working', callback: () => void app.commands.execute('iglu:keep-working') }],
        })
      }
    }
    void refresh()
    setInterval(() => void refresh(), every)
  },
}

export default plugin
