import { useState } from 'react'
import { ApiError, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button } from '../components'

/** Has Iglu gather a person's data, then downloads it: the link works once (spec §21.1). */
export function PersonalDataExport({ path, children, onDone, 'data-tour': tour }: { path: string; children: string; onDone?: () => void; 'data-tour': string }) {
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState('')
  const [error, setError] = useState('')
  const gather = () => {
    setBusy(true)
    setStatus('Gathering the data…')
    setError('')
    sendJSON<components['schemas']['PersonalDataExport']>('POST', path).then(
      ({ file, file_name }) => {
        setBusy(false)
        setStatus(`Downloading ${file_name}.`)
        window.location.assign(file)
        onDone?.()
      },
      (err: unknown) => {
        setBusy(false)
        setStatus('')
        setError(err instanceof ApiError ? err.message : 'The data could not be gathered. Try again.')
      },
    )
  }
  return (
    <>
      <Button onClick={gather} loading={busy} data-tour={tour}>
        {children}
      </Button>
      <span role="status">{status}</span>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </>
  )
}
