import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, sendFile } from '../api/client'
import type { components } from '../api/schema'
import { Button, Icon, TextField } from '../components'
import { dateFormat } from '../time'
import { Finishing, Frame } from './FirstStartFrame'
import { forget } from './firstStartView'
import { said } from './homeView'
import { IglooBuild } from './IglooBuild'

type Backup = components['schemas']['FirstStartBackup']

/** Enough of the file for Iglu to say what it is (POST /api/first-start/restore). */
const start = 2 << 20

const moment = dateFormat({ dateStyle: 'long', timeStyle: 'short' })

/** The way back from a backup: the file and its passphrase, a look at what it is, and a yes (home spec §49.4). */
export function Restore({ code, onGone }: { code: string; onGone: () => void }) {
  const navigate = useNavigate()
  const [file, setFile] = useState<File>()
  const [passphrase, setPassphrase] = useState('')
  const [wrong, setWrong] = useState<{ file?: string; passphrase?: string }>({})
  const [refused, setRefused] = useState('')
  const [busy, setBusy] = useState(false)
  const [found, setFound] = useState<Backup>()
  const [finish, setFinish] = useState<{ done?: Backup }>()
  const form = useRef<HTMLFormElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => heading.current?.focus(), [found, finish])
  useEffect(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(), [wrong])

  const send = (body: Blob, query: string) =>
    sendFile<Backup>(`/api/first-start/restore${query}`, body, 'application/octet-stream', { 'Iglu-Setup-Code': code, 'Iglu-Backup-Passphrase': encodeURIComponent(passphrase) })
  const failed = (e: unknown) => {
    if (e instanceof ApiError && (e.code === 'set_up' || e.status === 404)) return onGone()
    const about = e instanceof ApiError ? { wrong_passphrase: 'passphrase', not_a_backup: 'file', damaged: 'file', newer: 'file' }[e.code] : undefined
    if (!about) return setRefused(said(e))
    setFound(undefined)
    setWrong({ [about]: said(e) })
  }
  const look = async () => {
    const now = { file: file ? undefined : 'Choose the file of the backup.', passphrase: passphrase ? undefined : 'Enter the passphrase of the backup.' }
    setWrong(now)
    if (now.file || now.passphrase) return
    setBusy(true)
    try {
      setFound(await send(file!.slice(0, start), ''))
    } catch (e) {
      failed(e)
    }
    setBusy(false)
  }
  const restore = async () => {
    setFinish({})
    try {
      const done = await send(file!, '?confirm=true')
      forget(sessionStorage)
      setFinish({ done })
    } catch (e) {
      setFinish(undefined)
      failed(e)
    }
  }
  if (finish) {
    const done = finish.done
    return (
      <Finishing address={done && (done.address ?? window.location.origin)} restoring to={done?.home ? '/' : done?.address} go="Open Iglu">
        {done?.home ? 'It is as it was when the backup was made, with the passcode of that time.' : `People open it at ${done?.address}, as before. Your DNS and your HTTPS proxy have to point to this server.`}
        {done?.home && done.igloos > 0 && ' If Proxmox has lost an igloo, Home settings, Backups can bring it back.'}
        {done?.proxmox_lost && ` This server cannot use the Proxmox server of the backup. Connect it again in ${done.home ? 'Home settings' : 'Admin, Settings'}.`}
      </Finishing>
    )
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setRefused('')
    void (found ? restore() : look())
  }
  const refusal = refused && (
    <p className="refusal" role="alert">
      <Icon name="alert" /> {refused}
    </p>
  )
  return (
    <Frame>
      <form ref={form} className="assistant__form" onSubmit={submit} noValidate aria-labelledby="assistant-title">
        <header className="assistant__head">
          <IglooBuild step={found ? 2 : 1} steps={3} />
          <h1 id="assistant-title" ref={heading} tabIndex={-1}>
            {found ? 'Is this the one?' : 'Restore from a backup'}
          </h1>
          <p>{found ? 'Nothing has been changed yet.' : 'Iglu becomes what it was when the backup was made.'}</p>
        </header>
        {found && (
          <div className="assistant__body">
            {refusal}
            <Found backup={found} />
          </div>
        )}
        {/* Kept, so that Back finds the file still chosen: a page cannot choose it again. */}
        <div className="assistant__body" hidden={!!found}>
          {refusal}
          <TextField
            label="Backup file"
            type="file"
            help="Its name ends in .tar.gz.age."
            error={wrong.file}
            onChange={(e) => {
              setFile(e.target.files?.[0])
              setWrong({})
            }}
            data-tour="set-up-restore-file"
          />
          <TextField
            label="Passphrase"
            type="password"
            help="The one that was chosen for the backups. It is not the passcode."
            value={passphrase}
            error={wrong.passphrase}
            onChange={(e) => {
              setPassphrase(e.target.value)
              setWrong({})
            }}
            autoComplete="off"
            maxLength={1000}
            data-tour="set-up-restore-passphrase"
          />
        </div>
        <footer className="assistant__foot">
          <Button onClick={() => (found ? setFound(undefined) : void navigate('/set-up/welcome'))} data-tour="set-up-back">
            Back
          </Button>
          <p className="assistant__place" />
          <Button type="submit" variant="primary" loading={busy} data-tour="set-up-next">
            {found ? 'Restore' : 'Continue'}
          </Button>
        </footer>
      </form>
    </Frame>
  )
}

function Found({ backup }: { backup: Backup }) {
  return (
    <>
      <dl className="summary">
        {[
          [backup.home ? 'Iglu of' : 'Address', backup.of],
          ['Made', moment(backup.made_at)],
          ['Igloos', backup.igloos],
          ['Version', backup.version],
        ].map(([name, value]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <p className="assistant__note">
        The files in the igloos are not in a backup of Iglu. They are on the Proxmox server, or in its own backups.
      </p>
      <p className="assistant__note">
        <strong>Does the old Iglu still run? Switch it off first.</strong> Two of them get in each other’s way on the same Proxmox server.
      </p>
    </>
  )
}
