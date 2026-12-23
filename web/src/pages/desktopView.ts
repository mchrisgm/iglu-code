/** Why a desktop is not on the screen: Iglu's own code, `guacd-<status>`, or one of the page's: closed, lost, unknown. */
export type Ending = { code: string; message?: string }

/** What the page offers: it tries again by itself, asks, wants a sign-in, or there is nothing to try. */
type Then = 'retry' | 'ask' | 'sign-in' | 'stop'
export type Told = { title: string; text: string; then: Then }

const endings: Record<string, [title: string, then: Then, text?: string]> = {
  not_ready: ['The desktop is getting ready', 'retry', 'Windows is starting. This can take a few minutes the first time.'],
  stopping: ['Iglu is restarting', 'retry', 'Your work in the desktop stays open.'],
  lost: ['The connection was lost', 'retry', 'Your work in the desktop stays open.'],
  closed: ['The desktop closed', 'ask', 'You signed out of Windows, or it closed the session.'],
  settings_changed: ['The rules for this desktop changed', 'ask'],
  not_recorded: ['The desktop was not recorded', 'ask'],
  drive_full: ['The Iglu drive is full', 'ask'],
  too_many: ['Too many desktops are open', 'ask'],
  not_running: ['The igloo is not running', 'ask', 'Start it on the dashboard, then connect again.'],
  killed: ['The desktop was closed', 'ask'],
  signed_out: ['You are signed out', 'sign-in', 'Sign in to Iglu to go on. Your work in the desktop stays open.'],
  owner_away: ['The owner does not have the desktop open', 'retry', 'You see it here as soon as they open it.'],
  owner_left: ['The owner closed the desktop', 'retry', 'You see it here again as soon as they open it.'],
  not_allowed: ['You may not open this desktop', 'stop'],
  not_owner: ['This igloo is not yours any more', 'stop'],
  quarantined: ['This igloo is quarantined', 'stop'],
  emergency_stop: ['Igloos are stopped', 'stop'],
  not_found: ['There is no such desktop', 'stop', 'It was deleted, it is someone else’s, or it is not a Windows igloo.'],
  no_socket: ['The connection did not get through', 'ask', 'Iglu answers, but a connection that stays open does not. A proxy between you and Iglu may block WebSockets; tell your administrator if this goes on.'],
  // guacd's own, from the protocol's status codes.
  'guacd-519': ['The desktop does not answer yet', 'retry', 'Windows is starting, or has just got a new password.'],
  'guacd-769': ['The desktop is getting a new password', 'retry', 'Iglu does this by itself.'],
  'guacd-521': ['The desktop was opened somewhere else', 'ask', 'It can be open in one window at a time.'],
  'guacd-522': ['The desktop closed', 'ask', 'Nobody used it for a while.'],
  'guacd-523': ['The desktop closed', 'ask', 'You signed out of Windows, or it closed the session.'],
}

/** Tries, 3 seconds apart, before the page stops and asks: a first start of Windows takes minutes. */
export const mostTries = 100

/** What a person reads about an ending, and what the page does next. */
export function told({ code, message }: Ending, tries = 0): Told {
  const [title, then, text] = endings[code] ?? ['The desktop could not be shown', 'ask']
  const fallback = code.startsWith('guacd-') ? `The remote desktop gateway gave error ${code.slice(6)}. If this goes on, tell your administrator.` : 'Connect again. If this goes on, tell your administrator.'
  return { title, text: text ?? message ?? fallback, then: then === 'retry' && tries >= mostTries ? 'ask' : then }
}

/** A window in the pixels of its screen, which the desktop is made for; `ratio` of them make one of the page's. */
export const pixels = (width: number, height: number, ratio: number) => ({ width: Math.round(width * ratio), height: Math.round(height * ratio) })

/** What the tunnel is asked for. */
export const askFor = (width: number, height: number, ratio: number, timezone: string) => {
  const size = pixels(width, height, ratio)
  return new URLSearchParams({ width: `${size.width}`, height: `${size.height}`, dpi: `${Math.round(96 * ratio)}`, timezone }).toString()
}

/** Keys that the browser or the computer keeps for itself, as X11 keysyms. */
export const specialKeys: { name: string; keys: number[] }[] = [
  { name: 'Ctrl+Alt+Del', keys: [0xffe3, 0xffe9, 0xffff] },
  { name: 'Windows key', keys: [0xffeb] },
  { name: 'Alt+Tab', keys: [0xffe9, 0xff09] },
  { name: 'Alt+F4', keys: [0xffe9, 0xffc1] },
  { name: 'Esc', keys: [0xff1b] },
  { name: 'Tab', keys: [0xff09] },
]

/** A file on its way into or out of the desktop. */
export type Transfer = { id: number; name: string; in: boolean; percent?: number; state: 'moving' | 'done' | 'refused' | 'failed'; why?: string }

export function transferText(t: Transfer): string {
  switch (t.state) {
    case 'moving':
      return t.in ? `Sending, ${t.percent ?? 0}%` : 'Coming from the desktop'
    case 'done':
      return t.in ? 'In the Iglu drive' : 'Downloaded'
    case 'refused':
      return t.why || 'Not allowed to leave'
    case 'failed':
      return t.why || (t.in ? 'Not sent. Try again.' : 'Not downloaded. Copy it to the Download folder again.')
  }
}
