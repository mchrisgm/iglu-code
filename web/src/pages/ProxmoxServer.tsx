import { useEffect, useRef, useState } from 'react'
import { ApiError } from '../api/client'
import { copyText } from '../clipboard'
import { Button, Icon, Select, TextField } from '../components'
import { dateFormat } from '../time'
import { foundText, storageText, tokenCommand, type ProxmoxChoice, type ProxmoxLook } from './homeView'
import './home.css'

const dateOnly = dateFormat({ dateStyle: 'medium' })

/** A Proxmox server as it is typed, before and after it was tried. */
export type Typed = Required<ProxmoxChoice>
type Try = { address: string; token_id: string; secret: string; fingerprint?: string }

/**
 * Tries a Proxmox server and remembers what it said. Until it is connected,
 * the page's main button connects; a certificate that nothing vouches for is
 * shown first, and trusted only when the person says so.
 */
export function useProxmox(typed: Typed, onChange: (patch: Partial<Typed>) => void, look: (t: Try) => Promise<ProxmoxLook>) {
  const [found, setFound] = useState<ProxmoxLook>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const connect = async () => {
    const trusting = found?.certificate?.fingerprint ?? typed.fingerprint
    setBusy(true)
    setError('')
    try {
      const got = await look({ address: typed.address, token_id: typed.token_id, secret: typed.secret, ...(trusting && { fingerprint: trusting }) })
      setFound(got)
      if (!got.certificate) {
        const storages = got.storages?.filter((s) => s.fits) ?? []
        const storage = storages.some((s) => s.name === typed.storage) ? typed.storage : (storages[0]?.name ?? '')
        onChange({ address: got.address, fingerprint: trusting, storage })
      }
    } catch (e) {
      setFound(undefined)
      setError(e instanceof ApiError && e.detail ? e.detail : 'Iglu did not answer. Check your connection and try again.')
    } finally {
      setBusy(false)
    }
  }
  const edit = (patch: Partial<Typed>) => {
    setError('')
    // Another server or token has to be tried again, and its certificate read again.
    if (!('storage' in patch)) setFound(undefined)
    onChange({ ...('storage' in patch ? {} : { storage: '', fingerprint: '' }), ...patch })
  }
  const connected = found && !found.certificate ? found : undefined
  return { typed, found, busy, error, connected, connect, edit, action: connected ? undefined : found ? 'Trust this server' : 'Connect' }
}

/** The fields, the certificate to trust, and the storages to choose from. */
export function ProxmoxFields({ server }: { server: ReturnType<typeof useProxmox> }) {
  const { typed, found, error, connected, edit } = server
  const certificate = found?.certificate
  // What the server said may be below the edge of the window.
  const said = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (found || error) said.current?.scrollIntoView({ block: 'nearest' })
  }, [found, error])
  const fitting = found?.storages?.some((s) => s.fits)
  return (
    <>
      <TextField
        label="Address"
        help="Its name or IP address in your network."
        placeholder="192.168.1.10"
        value={typed.address}
        onChange={(e) => edit({ address: e.target.value })}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        maxLength={300}
        data-tour="proxmox-address"
      />
      <TextField
        label="Token ID"
        placeholder="iglu@pve!iglu"
        value={typed.token_id}
        onChange={(e) => edit({ token_id: e.target.value })}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        maxLength={200}
        data-tour="proxmox-token-id"
      />
      <TextField label="Token secret" type="password" value={typed.secret} onChange={(e) => edit({ secret: e.target.value })} autoComplete="off" maxLength={200} data-tour="proxmox-secret" />
      <div ref={said} role="status" className="proxmox__said">
        {certificate && (
          <section className="certificate" aria-label="The server’s certificate" data-tour="proxmox-certificate">
            <h2 className="certificate__title">Is this your server?</h2>
            <p>
              Nobody vouches for its certificate, which is normal for Proxmox at home. Compare this fingerprint with the one in Proxmox, under your node, System, Certificates.
            </p>
            <code className="certificate__print">{certificate.fingerprint}</code>
            <p className="text-secondary">
              For {certificate.names.join(', ')}. Valid until {dateOnly.format(new Date(certificate.expires_at))}.
            </p>
          </section>
        )}
        {connected && (
          <p className="connected" data-tour="proxmox-connected">
            <Icon name="check" /> Connected: {foundText(connected)}
          </p>
        )}
        {error && (
          <p className="refusal" data-tour="proxmox-refused">
            <Icon name="alert" /> {error}
          </p>
        )}
      </div>
      {connected && (
        <Select
          label="Storage for your igloos"
          help={fitting ? 'Where their disks are kept.' : undefined}
          error={fitting ? undefined : 'None of these can hold save points. Iglu needs ZFS, LVM-thin or Ceph. Add such a storage in Proxmox, then connect again.'}
          value={typed.storage}
          onChange={(e) => edit({ storage: e.target.value })}
          data-tour="proxmox-storage"
        >
          {!fitting && <option value="">None</option>}
          {connected.storages?.map((s) => (
            <option key={s.name} value={s.name} disabled={!s.fits}>
              {storageText(s)}
            </option>
          ))}
        </Select>
      )}
      {!found && <TokenHelp />}
    </>
  )
}

function TokenHelp() {
  return (
    <details className="howto" data-tour="proxmox-token-help">
      <summary>How do I get a token?</summary>
      <ol>
        <li>In Proxmox, choose your server on the left and open Shell.</li>
        <li>
          Run this command. It makes a user for Iglu that may touch only Iglu’s own machines.
          <Command text={tokenCommand} />
        </li>
        <li>It prints a table. “full-tokenid” is the token ID, and “value” is the secret.</li>
      </ol>
      <p>If the storage for your machines has another name than local-zfs, change the end of the command.</p>
    </details>
  )
}

/** A command to run elsewhere, with a button that copies it. */
export function Command({ text }: { text: string }) {
  const [said, setSaid] = useState('')
  return (
    <span className="command">
      <code tabIndex={0}>{text}</code>
      <Button
        onClick={() =>
          copyText(text).then(
            () => setSaid('Copied.'),
            () => setSaid('Your browser did not copy it. Select the text instead.'),
          )
        }
      >
        Copy
      </Button>
      <span role="status" className="text-secondary">
        {said}
      </span>
    </span>
  )
}
