// Who else is in this igloo (spec §12.19). Iglu puts this on every page of an
// igloo's apps. It is self-contained: the workspace serves none of Iglu's files.
(() => {
  if (window.top !== window) return
  const from = new URL('together', document.currentScript.src)
  const kept = 'iglu-together-small'
  let bar, line, more, link, toggle, guest

  const node = (tag, style) => {
    const el = document.createElement(tag)
    Object.assign(el.style, style)
    return el
  }
  // The page's own rules could reach what is not set here.
  const plain = { all: 'initial', font: '13px/1.4 system-ui, sans-serif', color: '#f8fafd' }
  const clickable = { ...plain, cursor: 'pointer', textDecoration: 'underline', padding: '4px 2px' }

  const small = () => {
    try { return sessionStorage.getItem(kept) === '1' } catch { return false }
  }
  const fold = () => {
    const less = small()
    for (const el of [line, more, link]) el.style.display = less || !el.textContent ? 'none' : 'inline'
    toggle.setAttribute('aria-expanded', String(!less))
    toggle.textContent = less ? toggle.dataset.count : 'Hide'
    toggle.setAttribute('aria-label', less ? 'Show who is in this session' : 'Hide who is in this session')
  }

  function build() {
    // Above the apps' own status bars, and clear of their corners.
    bar = node('div', { ...plain, position: 'fixed', zIndex: '2147483647', bottom: '30px', left: '12px', right: '12px', width: 'fit-content', margin: '0 auto',
      display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: '2px 10px', boxSizing: 'border-box', padding: '4px 14px',
      background: '#0b1e33', border: '1px solid #7cc4e8', borderRadius: '16px' })
    bar.dataset.tour = 'together'
    bar.setAttribute('role', 'region')
    bar.setAttribute('aria-label', 'Live collaboration')
    line = node('span', { ...plain, fontWeight: '600' })
    line.setAttribute('role', 'status')
    more = node('span', plain)
    link = node('a', clickable)
    link.target = '_blank'
    link.rel = 'noopener'
    toggle = node('button', clickable)
    toggle.type = 'button'
    toggle.addEventListener('click', () => {
      try { sessionStorage.setItem(kept, small() ? '0' : '1') } catch { /* it opens again with the page */ }
      fold()
    })
    for (const el of [link, toggle]) {
      el.addEventListener('focus', () => { el.style.outline = '2px solid #7cc4e8' })
      el.addEventListener('blur', () => { el.style.outline = 'none' })
    }
    bar.append(line, more, link, toggle)
    document.body.append(bar)
  }

  function show(people, count, note, to, label) {
    if (!people && !bar) return
    if (!bar) build()
    bar.style.display = people ? 'flex' : 'none'
    // Told to a screen reader only when it is new.
    if (line.textContent !== people) line.textContent = people
    more.textContent = note
    toggle.dataset.count = count
    link.textContent = label
    link.href = to
    fold()
  }

  function draw(said) {
    guest = said.role === 'pair' || said.role === 'watch' ? said : undefined
    const names = said.people.map((p) => `${p.name} (${p.role})`)
    let note = ''
    if (said.role === 'watch') onlyRead()
    if (guest) {
      const until = new Date(said.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
      note = said.role === 'pair' ? `You can edit until ${until}.` : `You’re watching until ${until}.`
    }
    show(names.length ? `Session with: ${names.join(', ')}` : '', `${names.length} in session`, note, said.link, guest ? 'Open the session' : 'Manage the session')
  }
  // The igloo takes no change from somebody who watches, so their own copy of a
  // notebook mustn't either: it would show what nobody else sees.
  const reading = ['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'PageUp', 'PageDown', 'Home', 'End', 'Tab', 'Escape', 'Shift', 'Control', 'Alt', 'Meta']
  let still = false
  function onlyRead() {
    if (still || !document.querySelector('.jp-LabShell')) return
    still = true
    const stop = (e) => {
      if (!e.target.closest?.('.jp-Notebook, .jp-FileEditor')) return
      if (e.type === 'keydown' && (reading.includes(e.key) || ((e.ctrlKey || e.metaKey) && 'acf'.includes(e.key.toLowerCase())))) return
      e.preventDefault()
      e.stopImmediatePropagation()
    }
    for (const type of ['keydown', 'beforeinput', 'paste', 'cut', 'drop']) addEventListener(type, stop, true)
    const style = document.createElement('style')
    style.textContent = '.jp-NotebookPanel-toolbar > :not([data-jp-item-name="read-only-indicator"], .jp-Toolbar-spacer), .jp-cell-toolbar, .jp-Notebook-footer { display: none !important }'
    document.head.append(style)
  }

  async function ask() {
    if (document.hidden) return
    try {
      const res = await fetch(from, { cache: 'no-store' })
      if (res.ok) draw(await res.json())
      else if (res.status === 404 && guest) {
        show('Your part in this session has ended.', 'Ended', '', guest.link, 'Open the session')
        guest = undefined
        clearInterval(every)
      }
    } catch { /* the next time tells */ }
  }
  const every = setInterval(ask, 10_000)
  document.addEventListener('visibilitychange', ask)
  if (document.body) ask()
  else addEventListener('DOMContentLoaded', ask)
})()
