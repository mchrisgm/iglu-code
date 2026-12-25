import { useState } from 'react'
import { ApiError, sendJSON } from '../api/client'
import { Button, Dialog, Select, TextField } from '../components'
import { catalogueLangs, importRequest, langName, type ImportFields } from './runtimeView'

const empty: ImportFields = { lang: '', platform: 'linux', version: '', url: '', checksum: '', signature_url: '', eol_date: '', notes: '' }

/** Imports a tool or an older version the upstream check does not offer, from its address (spec §12.22). */
export function RuntimeImport({ onDone, onStepUp }: { onDone: () => void; onStepUp: () => void }) {
  const [open, setOpen] = useState(false)
  const [fields, setFields] = useState(empty)
  const [errors, setErrors] = useState<Partial<Record<keyof ImportFields, string>>>({})
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const field = (name: keyof ImportFields) => ({
    value: fields[name],
    error: errors[name],
    onChange: (e: { target: { value: string } }) => {
      setFields((f) => ({ ...f, [name]: e.target.value }))
      setErrors((es) => ({ ...es, [name]: undefined }))
    },
  })
  const run = () => {
    const { body, errors: wrong } = importRequest(fields)
    setErrors(wrong ?? {})
    if (!body) return
    setBusy(true)
    setError(undefined)
    sendJSON('POST', '/api/admin/runtimes/import', body).then(
      () => {
        setBusy(false)
        setOpen(false)
        setFields(empty)
        onDone()
      },
      (e: unknown) => {
        setBusy(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') {
          setOpen(false)
          onStepUp()
        } else setError(failure.detail || 'Unable to import. Check your connection and try again.')
      },
    )
  }
  return (
    <>
      <Button
        variant="secondary"
        data-tour="runtimes-import"
        onClick={() => {
          setError(undefined)
          setOpen(true)
        }}
      >
        Import from address
      </Button>
      {open && (
        <Dialog
          open
          onClose={() => setOpen(false)}
          title="Import from address"
          footer={
            <>
              <Button onClick={() => setOpen(false)}>Cancel</Button>
              <Button variant="primary" loading={busy} onClick={run}>
                Import
              </Button>
            </>
          }
        >
          <p>For tools and versions Check for updates does not offer. Iglu downloads it, checks it, scans it and adds it unpublished. Large builds take a few minutes.</p>
          <Select label="Language or tool" {...field('lang')}>
            <option value="">Choose one</option>
            {catalogueLangs.map((l) => (
              <option key={l} value={l}>
                {langName(l)}
              </option>
            ))}
          </Select>
          <Select label="Build for" {...field('platform')}>
            <option value="linux">Linux igloos</option>
            <option value="windows">Windows igloos</option>
          </Select>
          <TextField label="Version" autoComplete="off" spellCheck={false} {...field('version')} />
          <TextField label="Artifact address" type="url" autoComplete="off" spellCheck={false} help="On a host in runtimes.download_hosts." {...field('url')} />
          <TextField label="Published checksum" autoComplete="off" spellCheck={false} help="SHA-256 or SHA-512, from a source you trust." {...field('checksum')} />
          <TextField label="Signature address (optional)" type="url" autoComplete="off" spellCheck={false} help="Needed where upstream signs its releases, such as Node.js, Java, Rust and Go." {...field('signature_url')} />
          <TextField label="End of life (optional)" type="date" {...field('eol_date')} />
          <TextField label="Notes (optional)" {...field('notes')} />
          {error && (
            <p className="notice notice--error" role="alert">
              {error}
            </p>
          )}
        </Dialog>
      )}
    </>
  )
}
