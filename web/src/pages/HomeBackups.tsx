import { useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, ButtonLink, ErrorState, Skeleton, TextField, Time } from '../components'
import { dateFormat } from '../time'
import { Outcome } from './HomePasscode'
import { said, type HomeBackup } from './homeView'
import { useLoad } from './useLoad'

type LostIgloos = components['schemas']['HomeLostIgloos']

const moment = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })

const save = (body: { passcode?: string; passphrase?: string; folder?: string }) => sendJSON<HomeBackup>('PUT', '/api/home/backup', body)

/** Home settings, Backups: one file that brings Iglu back, on demand and every day (home spec §49.2). */
export function BackupSettings() {
  const loaded = useLoad(() => getJSON<HomeBackup>('/api/home/backup'))
  const [saved, setSaved] = useState<HomeBackup>()
  const now = saved ?? (loaded.status === 'ready' ? loaded.data : undefined)
  return (
    <main className="page" data-tour="home-backups">
      <h1>Backups</h1>
      <p className="page__hint">
        One encrypted file holds everything that Iglu knows: your igloos, your settings and your history. If this server is ever lost, start a new Iglu and choose “Restore from a backup” on its first page.
      </p>
      <Lost />
      {!now && loaded.status === 'loading' && <Skeleton label="Loading the backups" lines={4} />}
      {!now && loaded.status === 'error' && (
        <ErrorState title="Unable to load the backups" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {now && <Passphrase set={now.passphrase} onSaved={setSaved} />}
      {now?.passphrase && (
        <>
          <section aria-labelledby="backup-now">
            <h2 id="backup-now">Back up now</h2>
            <p className="page__hint">
              Keep the file somewhere else than on this server. The files in your igloos are not in it: Proxmox backs those up, as set under <Link to="/admin/backups">Igloo backups</Link>.
            </p>
            <div>
              <ButtonLink variant="primary" href="/api/home/backup/file" download data-tour="home-backups-now">
                Download a backup
              </ButtonLink>
            </div>
          </section>
          <Daily now={now} onSaved={setSaved} />
        </>
      )}
    </main>
  )
}

/** The igloos that Proxmox does not have, such as after a restore on another server. Nothing where none is missing. */
function Lost() {
  const loaded = useLoad(() => getJSON<LostIgloos>('/api/home/backup/igloos'))
  const [left, setLeft] = useState<LostIgloos>()
  const [busy, setBusy] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string }>()
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to compare your igloos with the Proxmox server" onRetry={loaded.retry}>
        Check that the Proxmox server runs and try again.
      </ErrorState>
    )
  const igloos = (left ?? (loaded.status === 'ready' ? loaded.data : undefined))?.igloos ?? []
  if (!igloos.length && !outcome) return null
  const back = igloos.filter((i) => i.backup_at).length
  const restore = () => {
    setBusy(true)
    setOutcome(undefined)
    sendJSON<LostIgloos>('POST', '/api/home/backup/igloos').then(
      (got) => {
        setBusy(false)
        setLeft(got)
        setOutcome({ ok: true, text: 'They come back one after the other. Your dashboard shows how far they are.' })
      },
      (e: unknown) => {
        setBusy(false)
        setOutcome({ ok: false, text: said(e) })
      },
    )
  }
  return (
    <section aria-labelledby="backup-lost" data-tour="home-backups-lost">
      <h2 id="backup-lost">Missing igloos</h2>
      {igloos.length > 0 && (
        <>
          <p className="page__hint">Your Proxmox server does not have these. They can come back from the backups that Proxmox made of them, without what was changed later.</p>
          <ul className="rows" aria-labelledby="backup-lost">
            {igloos.map((i) => (
              <li key={i.id}>
                <div className="rows__title rows__long">{i.name}</div>
                <div className="rows__meta">
                  {i.backup_at ? (
                    <span>
                      Backup of <Time at={i.backup_at}>{moment(i.backup_at)}</Time>
                    </span>
                  ) : (
                    i.why
                  )}
                </div>
              </li>
            ))}
          </ul>
          {back < igloos.length && (
            <p className="page__hint">
              Does Proxmox keep its backups on another storage? Set the backup storage in <Link to="/admin/settings/cluster_backup_dr">Settings</Link>.
            </p>
          )}
        </>
      )}
      {back > 0 && (
        <div>
          <Button variant="primary" loading={busy} onClick={restore} data-tour="home-backups-lost-restore">
            {back === 1 ? 'Bring back 1 igloo' : `Bring back ${back} igloos`}
          </Button>
        </div>
      )}
      <Outcome {...outcome} />
    </section>
  )
}

function Daily({ now, onSaved }: { now: HomeBackup; onSaved: (got: HomeBackup) => void }) {
  const [folder, setFolder] = useState(now.folder)
  const [wrong, setWrong] = useState('')
  const [busy, setBusy] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string }>()
  const form = useRef<HTMLFormElement>(null)
  const change = (to: string, done: string) => {
    setBusy(true)
    setOutcome(undefined)
    setWrong('')
    save({ folder: to }).then(
      (got) => {
        setBusy(false)
        setFolder(got.folder)
        if (!to) form.current?.querySelector('input')?.focus() // the button pressed is gone
        onSaved(got)
        setOutcome({ ok: true, text: done })
      },
      (e: unknown) => {
        setBusy(false)
        if (!(e instanceof ApiError && e.code === 'wrong_folder')) return setOutcome({ ok: false, text: said(e) })
        setWrong(said(e))
        form.current?.querySelector('input')?.focus()
      },
    )
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    change(folder.trim(), 'Iglu backs itself up here every day.')
  }
  return (
    <section aria-labelledby="backup-daily">
      <h2 id="backup-daily">Every day</h2>
      <p className="page__hint">Iglu puts a new backup into a folder every day and keeps the last 14. Another disk, or a share on your network, still has them when this server is gone.</p>
      {now.problem && (
        <p className="notice notice--error" role="alert">
          The last try failed. {now.problem}
        </p>
      )}
      {now.last_at && (
        <p>
          Last backup: <Time at={now.last_at}>{moment(now.last_at)}</Time>.
        </p>
      )}
      <form className="home-form" noValidate onSubmit={submit} ref={form}>
        <TextField
          label="Folder on the server"
          placeholder="/mnt/backups/iglu"
          help="Iglu makes it if there is none, and has to be allowed to write there."
          error={wrong}
          value={folder}
          onChange={(e) => {
            setFolder(e.target.value)
            setWrong('')
          }}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={500}
          data-tour="home-backups-folder"
        />
        <div className="page__actions">
          <Button type="submit" loading={busy} data-tour="home-backups-daily">
            {now.folder ? 'Change the folder' : 'Back up every day'}
          </Button>
          {now.folder && (
            <Button variant="ghost" onClick={() => change('', 'Iglu makes no daily backups any more. The files in the folder stay.')} data-tour="home-backups-stop">
              Stop
            </Button>
          )}
        </div>
      </form>
      <Outcome {...outcome} />
    </section>
  )
}

const blank = { passphrase: '', again: '', passcode: '' }

function Passphrase({ set, onSaved }: { set: boolean; onSaved: (got: HomeBackup) => void }) {
  // Undefined until the form was opened or closed, which moves the focus.
  const [open, setOpen] = useState<boolean>()
  const [typed, setTyped] = useState(blank)
  const [wrong, setWrong] = useState<Partial<typeof blank>>({})
  const [busy, setBusy] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string }>()
  const form = useRef<HTMLFormElement>(null)
  const field = (name: keyof typeof blank) => ({
    type: 'password',
    value: typed[name],
    error: wrong[name],
    onChange: (e: { target: { value: string } }) => {
      setTyped({ ...typed, [name]: e.target.value })
      setWrong({ ...wrong, [name]: undefined })
    },
  })
  const refuse = (now: Partial<typeof blank>) => {
    setWrong(now)
    const first = (['passphrase', 'again', 'passcode'] as const).findIndex((n) => now[n])
    form.current?.querySelectorAll('input')[first]?.focus()
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const now = {
      passphrase: [...typed.passphrase].length >= 12 ? undefined : 'Use at least 12 characters. A few words are good.',
      again: typed.again === typed.passphrase ? undefined : 'This is not the same passphrase.',
      passcode: typed.passcode ? undefined : 'Enter your passcode.',
    }
    if (now.passphrase || now.again || now.passcode) return refuse(now)
    setBusy(true)
    setOutcome(undefined)
    save({ passphrase: typed.passphrase, passcode: typed.passcode }).then(
      (got) => {
        setBusy(false)
        setOpen(false)
        setTyped(blank)
        onSaved(got)
        setOutcome({ ok: true, text: set ? 'New backups open with the new passphrase. Older ones still need the old one.' : 'Passphrase saved. You can make backups now.' })
      },
      (err: unknown) => {
        setBusy(false)
        const code = err instanceof ApiError ? err.code : ''
        if (code === 'wrong_passcode') refuse({ passcode: 'That is not your passcode.' })
        else if (code === 'weak_passphrase') refuse({ passphrase: said(err) })
        else setOutcome({ ok: false, text: said(err) })
      },
    )
  }
  return (
    <section aria-labelledby="backup-passphrase">
      <h2 id="backup-passphrase">{set ? 'Passphrase' : 'First, choose a passphrase'}</h2>
      <p className="page__hint">A backup holds every secret of this Iglu, so only its passphrase opens it. Nobody can recover it for you: keep it in a password manager, or on paper, and not only on this server.</p>
      {set && !open ? (
        <div>
          <Button onClick={() => setOpen(true)} autoFocus={open === false} data-tour="home-backups-change">
            Change the passphrase
          </Button>
        </div>
      ) : (
        <form className="home-form" noValidate onSubmit={submit} ref={form}>
          <TextField label="Passphrase" autoFocus={open} help="At least 12 characters." autoComplete="new-password" maxLength={200} {...field('passphrase')} data-tour="home-backups-passphrase" />
          <TextField label="Passphrase again" autoComplete="new-password" maxLength={200} {...field('again')} data-tour="home-backups-again" />
          <TextField label="Your passcode" autoComplete="current-password" maxLength={72} {...field('passcode')} data-tour="home-backups-passcode" />
          <div className="page__actions">
            <Button type="submit" variant={set ? 'secondary' : 'primary'} loading={busy} data-tour="home-backups-save">
              Save passphrase
            </Button>
            {set && (
              <Button variant="ghost" onClick={() => setOpen(false)}>
                Cancel
              </Button>
            )}
          </div>
        </form>
      )}
      <Outcome {...outcome} />
    </section>
  )
}
