import * as vscode from 'vscode'
import { socketPath, type EditorInfo } from './info'
import { keepWorking, readIgloo, reportStep, testSource } from './socket'
import { dataRows, hostedSites, hostingRows, iglooRows, jobRows, learnRows, namePortLink, pinWarnings, recorded, renameSiteLink, shouldWarn, snippetsOf, statusText, testText, tutorialsOf, type Row } from './view'

/** How often the extension asks the agent again. */
const every = 30_000

const when = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format

/** A panel of the Iglu view, drawn from the latest information. */
class Panel implements vscode.TreeDataProvider<Row> {
  private readonly changed = new vscode.EventEmitter<void>()
  readonly onDidChangeTreeData = this.changed.event
  constructor(private readonly rows: () => Row[]) {}
  refresh() {
    this.changed.fire()
  }
  getTreeItem(row: Row): vscode.TreeItem {
    const item = new vscode.TreeItem(row.label)
    item.description = row.description
    item.tooltip = row.tooltip
    item.contextValue = row.context
    if (row.icon) item.iconPath = new vscode.ThemeIcon(row.icon)
    if (row.command) item.command = { command: row.command.id, title: row.label, arguments: row.command.args }
    return item
  }
  getChildren(): Row[] {
    return this.rows()
  }
}

export function activate(context: vscode.ExtensionContext) {
  let info: EditorInfo | undefined
  let warnedFor: string | undefined
  const saidPins = new Set<string>()
  const status = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 100)
  status.command = 'iglu.openIgloo'
  status.name = 'Iglu'
  const downloads = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 98)
  downloads.command = 'iglu.downloads'
  downloads.name = 'Iglu downloads'
  downloads.text = '$(cloud-download) Downloads'
  downloads.tooltip = 'Take files out of the igloo, in Iglu'
  const sitesStatus = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 99)
  sitesStatus.command = 'iglu.hostedSites'
  sitesStatus.name = 'Iglu hosted sites'
  sitesStatus.tooltip = 'Open this igloo’s Hosting tab in Iglu.'
  const recordedStatus = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 97)
  recordedStatus.command = 'iglu.openIgloo'
  recordedStatus.name = 'Iglu command audit'
  recordedStatus.text = `$(record) ${recorded.text}`
  recordedStatus.tooltip = recorded.tip

  const none = (): Row[] => []
  const panels = {
    'iglu.igloo': new Panel(() => (info ? iglooRows(info) : none())),
    'iglu.data': new Panel(() => (info ? dataRows(info) : none())),
    'iglu.hosting': new Panel(() => (info ? hostingRows(info) : none())),
    'iglu.jobs': new Panel(() => (info ? jobRows(info, (iso) => when(new Date(iso))) : none())),
    'iglu.learn': new Panel(() => (info ? learnRows(info) : none())),
    'iglu.help': new Panel(() => [
      { label: 'Keyboard shortcuts', command: { id: 'iglu.shortcuts' }, icon: 'keyboard' },
      ...(info ? [{ label: 'Help', command: { id: 'iglu.help' }, icon: 'question' }, ...(info.links.report ? [{ label: 'Report a problem', command: { id: 'iglu.reportProblem' }, icon: 'report' }] : []), { label: 'Open the igloo in Iglu', command: { id: 'iglu.openIgloo' }, icon: 'link-external' }] : []),
    ]),
  }
  const views = Object.entries(panels).map(([id, panel]) => vscode.window.createTreeView(id, { treeDataProvider: panel }))
  context.subscriptions.push(...views)

  /**
   * Marks a Get started step done when the person really does it: VS Code
   * ticks the step through its onContext completion event, and Iglu hears of
   * it once so the learning centre shows it too (spec §29.3).
   */
  const reported = new Set(context.globalState.get<string[]>('iglu.tutorialSteps', []))
  const done = (step: string) => {
    void vscode.commands.executeCommand('setContext', `iglu.tutorial.${step}`, true)
    if (reported.has(step)) return
    reportStep(socketPath, step).then(
      () => {
        reported.add(step)
        void context.globalState.update('iglu.tutorialSteps', [...reported])
      },
      () => undefined, // Iglu hears of it the next time the step is done.
    )
  }
  if (vscode.window.terminals.length > 0) done('terminal')
  context.subscriptions.push(vscode.window.onDidOpenTerminal(() => done('terminal')))
  for (const view of views) context.subscriptions.push(view.onDidChangeVisibility((e) => e.visible && done('help')))
  watchPushes(() => done('git'), context)

  const refresh = async () => {
    try {
      info = await readIgloo(socketPath)
    } catch {
      info = undefined
    }
    for (const panel of Object.values(panels)) panel.refresh()
    if (info && info.sites.length > 0) done('site')
    if (!info) {
      status.hide()
      downloads.hide()
      sitesStatus.hide()
      recordedStatus.hide()
      return
    }
    status.text = `$(home) ${statusText(info, Date.now())}`
    status.tooltip = 'Your igloo. Click to open it in Iglu.'
    status.show()
    if (info.links.downloads) downloads.show()
    else downloads.hide()
    if (info.commands_recorded) recordedStatus.show()
    else recordedStatus.hide()
    const hosted = hostedSites(info)
    if (hosted) {
      sitesStatus.text = `$(globe) ${hosted.text}`
      sitesStatus.show()
    } else sitesStatus.hide()
    for (const message of pinWarnings(info, saidPins)) {
      saidPins.add(message)
      // Access to Language versions is asked for in the igloo's Edit settings.
      void vscode.window.showWarningMessage(message, 'Request access').then((pick) => {
        if (pick === 'Request access') void open((i) => i.links.settings)()
      })
    }
    if (shouldWarn(info, Date.now(), warnedFor)) {
      warnedFor = info.idle_stop_at
      void vscode.window.showWarningMessage(`${info.name} stops soon because nobody has used it for a while. Iglu saves it first.`, 'Keep working').then((pick) => {
        if (pick === 'Keep working') void vscode.commands.executeCommand('iglu.keepWorking')
      })
    }
  }

  /** Opens a deep link into Iglu: the action runs there, under the person's own session. */
  const open = (link: (i: EditorInfo) => string) => () => (info ? vscode.env.openExternal(vscode.Uri.parse(link(info))) : notReady())
  const notReady = () => vscode.window.showInformationMessage('Iglu can’t be reached from this editor yet.')
  // A row's click passes its index; its context menu passes the row itself.
  const which = <T extends { name: string }>(list: T[] | undefined, i: unknown): T | undefined =>
    typeof i === 'number' ? list?.[i] : list?.find((x) => x.name === (i as Row | undefined)?.label)
  const source = (i: unknown) => which(info?.sources, i)

  const pickSource = async () => {
    if (!info || info.sources.length === 0) return void vscode.window.showInformationMessage('No data sources are attached to this igloo.')
    const picked = await vscode.window.showQuickPick(
      info.sources.map((s, i) => ({ label: s.name, description: `${s.environment} · ${s.mode}`, i })),
      { title: 'Insert a snippet for which data source?' },
    )
    return picked && info.sources[picked.i]
  }
  const pickSnippet = async (s: { snippets: Record<string, string> }) => {
    const all = snippetsOf(s)
    const picked = all.length === 1 ? all[0] : await vscode.window.showQuickPick(all, { title: 'Which language?' })
    return picked?.code
  }

  context.subscriptions.push(
    status,
    downloads,
    sitesStatus,
    recordedStatus,
    vscode.commands.registerCommand('iglu.hostedSites', open((i) => hostedSites(i)?.url ?? i.links.igloo)),
    vscode.commands.registerCommand('iglu.refresh', refresh),
    vscode.commands.registerCommand('iglu.finish', open((i) => i.links.finish)),
    vscode.commands.registerCommand('iglu.openIgloo', open((i) => i.links.igloo)),
    vscode.commands.registerCommand('iglu.help', open((i) => i.links.help)),
    vscode.commands.registerCommand('iglu.reportProblem', open((i) => i.links.report ?? i.links.help)),
    vscode.commands.registerCommand('iglu.settings', open((i) => i.links.settings)),
    vscode.commands.registerCommand('iglu.savePoints', open((i) => i.links.save_points)),
    vscode.commands.registerCommand('iglu.downloads', () =>
      info && !info.links.downloads ? vscode.window.showInformationMessage('Files may not be downloaded from this igloo.') : open((i) => i.links.downloads!)(),
    ),
    vscode.commands.registerCommand('iglu.keepWorking', async () => {
      try {
        await keepWorking(socketPath)
        void vscode.window.setStatusBarMessage('Iglu: the igloo keeps running.', 5000)
      } catch {
        void vscode.window.showErrorMessage('Iglu could not be told. Open the igloo in Iglu to keep it running.')
      }
    }),
    vscode.commands.registerCommand('iglu.insertSnippet', async () => {
      const s = await pickSource()
      const text = s && (await pickSnippet(s))
      const editor = vscode.window.activeTextEditor
      if (!text) return
      done('data')
      if (!editor) return void vscode.env.clipboard.writeText(text).then(() => vscode.window.showInformationMessage('No file is open, so the snippet was copied.'))
      await editor.insertSnippet(new vscode.SnippetString().appendText(text))
    }),
    vscode.commands.registerCommand('iglu.copySnippet', async (i?: unknown) => {
      const s = source(i) ?? (await pickSource())
      const text = s && (await pickSnippet(s))
      if (!text) return
      await vscode.env.clipboard.writeText(text)
      done('data')
    }),
    vscode.commands.registerCommand('iglu.testSource', async (i?: unknown) => {
      const s = source(i) ?? (await pickSource())
      if (!s) return
      try {
        const t = await vscode.window.withProgress({ location: vscode.ProgressLocation.Notification, title: `Testing ${s.name}…` }, () => testSource(socketPath, s.slug))
        void (t.ok ? vscode.window.showInformationMessage(testText(s.name, t)) : vscode.window.showWarningMessage(testText(s.name, t)))
      } catch {
        void vscode.window.showErrorMessage(`Iglu could not test ${s.name}. Try it from a terminal in the igloo.`)
      }
    }),
    vscode.commands.registerCommand('iglu.copyEnvVars', async (i?: unknown) => {
      const s = source(i)
      if (s) await vscode.env.clipboard.writeText(s.env_vars.join('\n'))
    }),
    vscode.commands.registerCommand('iglu.openSite', (i?: unknown) => {
      const site = which(info?.sites, i)
      if (site?.url.startsWith('https://')) void vscode.env.openExternal(vscode.Uri.parse(site.url))
    }),
    vscode.commands.registerCommand('iglu.namePort', async (i?: unknown) => {
      if (!info) return void notReady()
      let port = typeof i === 'number' ? info.ports[i]?.port : info.ports.find((p) => `Port ${p.port}` === (i as Row | undefined)?.label)?.port
      if (port === undefined) {
        if (info.ports.length === 0) return void vscode.window.showInformationMessage('Nothing is listening in the igloo.')
        const picked = await vscode.window.showQuickPick(
          info.ports.map((p) => ({ label: `Port ${p.port}`, description: p.process, port: p.port })),
          { title: 'Name which port?' },
        )
        port = picked?.port
      }
      if (port !== undefined) await open((x) => namePortLink(x, port))()
    }),
    vscode.commands.registerCommand('iglu.renameSite', (i?: unknown) => {
      const site = which(info?.sites, i)
      if (site) void open((x) => renameSiteLink(x, site.name))()
    }),
    vscode.commands.registerCommand('iglu.runJob', (i?: unknown) => {
      const url = which(info?.jobs, i)?.run_url
      if (url?.startsWith('https://')) void vscode.env.openExternal(vscode.Uri.parse(url))
    }),
    vscode.commands.registerCommand('iglu.requestAccess', (i: number) => {
      const url = info?.discoverable[i]?.url
      if (url?.startsWith('https://')) void vscode.env.openExternal(vscode.Uri.parse(url))
    }),
    vscode.commands.registerCommand('iglu.openTutorial', (i: number) => {
      const url = info && tutorialsOf(info)[i]?.url
      if (url?.startsWith('https://')) void vscode.env.openExternal(vscode.Uri.parse(url))
    }),
    vscode.commands.registerCommand('iglu.shortcuts', () => vscode.commands.executeCommand('workbench.action.openGlobalKeybindings', 'iglu.')),
  )
  void refresh()
  const timer = setInterval(() => void refresh(), every)
  context.subscriptions.push({ dispose: () => clearInterval(timer) })
}

/** The part of the built-in git extension's API this uses (vscode.git, API version 1). */
interface GitRepository {
  state: { HEAD?: { commit?: string; upstream?: unknown; ahead?: number }; onDidChange: vscode.Event<void> }
}
interface GitAPI {
  repositories: GitRepository[]
  onDidOpenRepository: vscode.Event<GitRepository>
}

/** Calls pushed once a repository has a new commit that is also on its upstream: committed and pushed. */
function watchPushes(pushed: () => void, context: vscode.ExtensionContext) {
  const git = vscode.extensions.getExtension<{ getAPI(version: 1): GitAPI }>('vscode.git')
  if (!git) return
  const watch = (repo: GitRepository) => {
    const first = repo.state.HEAD?.commit
    context.subscriptions.push(
      repo.state.onDidChange(() => {
        const head = repo.state.HEAD
        if (head?.commit && head.commit !== first && head.upstream && head.ahead === 0) pushed()
      }),
    )
  }
  void Promise.resolve(git.isActive ? git.exports : git.activate()).then((exports) => {
    const api = exports.getAPI(1)
    api.repositories.forEach(watch)
    context.subscriptions.push(api.onDidOpenRepository(watch))
  }, () => undefined)
}

export function deactivate() {}
