// Makes Iglu's copy of the Open Collaboration Tools extension (spec §12.19):
//
//   node patch.mjs <the unpacked .vsix of 0.4.1>
//
// run at the template build (provision.sh). Every change must find its place
// exactly once, so another version fails here instead of shipping unguarded.
import { copyFileSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const dir = join(process.argv[2], 'extension')
const edit = (file, changes) => {
  let text = readFileSync(join(dir, file), 'utf8')
  for (const [old, by] of changes) {
    const at = text.indexOf(old)
    if (at < 0 || text.indexOf(old, at + 1) >= 0) throw new Error(`${file}: not found exactly once: ${old}`)
    text = text.slice(0, at) + by + text.slice(at + old.length)
  }
  writeFileSync(join(dir, file), text)
}

for (const file of ['guard.js', 'room.js']) copyFileSync(join(dirname(fileURLToPath(import.meta.url)), file), join(dir, `dist/iglu-${file}`))
edit('dist/extension.js', [
  // The agent signs people in, so the sign-in answer carries no pass.
  ['this.userAuthToken=e.userToken', 'this.userAuthToken=e.userToken||"iglu"'],
  // Everything other people's editors send goes past the guard.
  ['try{let o=await i(n.origin,...n.content.params??[])', 'try{if(!iglu.may(this,n.origin,n.content.method,n.content.params??[],n!==t))throw new Error("Iglu does not allow this here.");let o=await i(n.origin,...n.content.params??[])'],
  ['}i(t.origin,...n.content.params??[])', '}iglu.may(this,t.origin,n.content.method,n.content.params??[],n!==t)&&i(t.origin,...n.content.params??[])'],
  ['e.host?this.onDidJoinRoom(e.host):this.ready()', 'this.owner=e.host?.id,e.host?this.onDidJoinRoom(e.host):this.ready()'],
  // What the owner's editor keeps to itself.
  ['isPathExcluded(e){if(!this.host)return!1;', 'isPathExcluded(e){if(!this.host)return!1;if(!iglu.shared(e))return!0;'],
  ['s.getProtocolPath=t;', 's.getProtocolPath=h=>{let u=t(h);return u===void 0||iglu.shared(u)?u:void 0};'],
  // A guest opening a file must not take the owner's screen, or open a hidden one.
  [
    'let i=nt.getResourceUri(n);if(i){let s=await te.workspace.openTextDocument(i);await te.window.showTextDocument(s,{preview:!1})}',
    'let i=iglu.shared(n)&&nt.getResourceUri(n);if(i){await te.workspace.openTextDocument(i),await te.commands.executeCommand("vscode.open",i,{background:!0,preview:!1})}',
  ],
  // There is no code to hand around: Iglu invites people, and room.js opens and joins.
  [
    'let i=await e.get(wt).tryConnect();i?await',
    'let i=await e.get(wt).tryConnect().catch(()=>{});require("./iglu-room.js").start(r,e.get(wt),()=>Ce.Current,()=>Ye.getServerUrl()),i?await',
  ],
  ['location:Te.ProgressLocation.Notification,title:Te.l10n.t("Creating Session")', 'location:Te.ProgressLocation.Window,title:Te.l10n.t("Creating Session")'],
  ['location:Te.ProgressLocation.Notification,title:Te.l10n.t("Joining Session")', 'location:Te.ProgressLocation.Window,title:Te.l10n.t("Joining Session")'],
  ['showError(e,t,n,i){n.isC', 'showError(e,t,n,i){return void console.warn("iglu: the shared editor",xg(t,Or));n.isC'],
  // The status bar says who can see this, and shows them on a click.
  [
    'this.statusBarItem.command=e,this.statusBarItem.tooltip=Si.l10n.t("Start a collaboration session"),this.statusBarItem.show(),',
    'this.statusBarItem.name="Working together",this.statusBarItem.command="oct.roomView.focus",this.statusBarItem.tooltip="Show who is in this session. Iglu starts and ends it.",',
  ],
  ['setState(e){switch(e){case 0:this.statusBarItem.text="$(git-compare) Open Collaboration"', 'setState(e){e||process.env.IGLU_COLLAB_ROLE?this.statusBarItem.show():this.statusBarItem.hide();switch(e){case 0:this.statusBarItem.text="$(sync~spin) Waiting for the owner to open VS Code"'],
  ['await Te.env.clipboard.writeText(o.roomId);', ''],
  ['return Te.window.showInformationMessage(d,h,u).then(', 'return Promise.resolve().then('],
  ['"use strict";var eR=', '"use strict";var iglu=require("./iglu-guard.js"),eR='],
])

// A name of its own, so no gallery replaces it, and Iglu's defaults.
const manifest = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8'))
if (manifest.version !== '0.4.1') throw new Error(`Open Collaboration Tools ${manifest.version}: only 0.4.1 has been checked`)
Object.assign(manifest, { publisher: 'iglu', name: 'open-collaboration', displayName: 'Working together (Iglu)' })
delete manifest.browser
// What starts and ends a session is in Iglu.
for (const command of ['createRoom', 'joinRoom', 'closeConnection', 'signOut', 'startAgent']) manifest.contributes.menus.commandPalette.push({ command: `oct.${command}`, when: 'false' })
const settings = [manifest.contributes.configuration].flat().map((c) => c.properties)
for (const [key, value] of Object.entries({
  'oct.serverUrl': 'http://127.0.0.1:8086',
  'oct.alwaysAskToOverrideServerUrl': false,
  'oct.joinAcceptMode': 'auto',
})) {
  const of = settings.find((s) => s[key])
  if (!of) throw new Error(`package.json: no setting ${key}`)
  of[key].default = value
}
writeFileSync(join(dir, 'package.json'), JSON.stringify(manifest, null, 2))
edit('../extension.vsixmanifest', [['Id="open-collaboration-tools" Version="0.4.1" Publisher="typefox"', 'Id="open-collaboration" Version="0.4.1" Publisher="iglu"']])
