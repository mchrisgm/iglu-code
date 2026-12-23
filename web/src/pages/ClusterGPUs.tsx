import { useEffect, useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Dialog, ErrorState, Select, Skeleton, StatusBadge } from '../components'
import { type GPU, gpuState, heldText, useText } from './gpuView'
import { useLoad } from './useLoad'

type Cards = { gpus: GPU[] }
const read = () => getJSON<Cards>('/api/admin/gpus')

/** The cluster's graphics cards, who holds them and what each is used for (spec §12.17). */
export function ClusterGPUs({ canManage }: { canManage: boolean }) {
  const loaded = useLoad<Cards>(read)
  const [fresh, setFresh] = useState<Cards>()
  const [changing, setChanging] = useState<GPU>()
  const [notice, setNotice] = useState('')
  const cards = (fresh ?? (loaded.status === 'ready' ? loaded.data : undefined))?.gpus
  // A card being split is read again every 5 seconds; a failed read keeps the last one.
  const waiting = !!cards?.some((g) => g.state === 'not_ready')
  useEffect(() => {
    if (!waiting) return
    const timer = setInterval(() => read().then(setFresh, () => {}), 5000)
    return () => clearInterval(timer)
  }, [waiting])
  return (
    <section aria-labelledby="gpus" data-tour="cluster-gpus">
      <h2 id="gpus">GPUs</h2>
      <p className="page__hint">The NVIDIA cards iglu-hostd found on the nodes. Igloos get a card only once you choose its use, and hold it while they run.</p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {!cards ? (
        loaded.status === 'error' ? (
          <ErrorState title="Unable to load the GPUs" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading the GPUs" lines={2} />
        )
      ) : cards.length === 0 ? (
        <p>No node has one that Iglu can see. A new card appears here within a minute, on a node that runs iglu-hostd.</p>
      ) : (
        <ul className="rows" aria-label="GPUs">
          {cards.map((g) => {
            const state = gpuState[g.state]
            return (
              <li key={g.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{g.model || 'Unknown card'}</span>
                    {(g.mode !== 'off' || g.state === 'missing') && <StatusBadge tone={state.tone}>{state.label}</StatusBadge>}
                  </div>
                  <div className="rows__meta">
                    <span>
                      {useText[g.mode]}
                      {g.mig_profile && ` of ${g.mig_profile}`}
                    </span>
                    {g.mode !== 'off' && <span>{heldText(g)}</span>}
                    {g.memory_gb > 0 && <span>{g.memory_gb} GB</span>}
                  </div>
                  <div className="rows__meta">
                    <span>
                      {g.pci_address} on {g.node}
                    </span>
                    {g.driver && <span>Driver {g.driver}</span>}
                  </div>
                  {g.state_reason && <div className="rows__meta">{g.state_reason}</div>}
                  {g.holders.length > 0 && <div className="rows__meta">Held by {g.holders.map((h) => `${h.name} (${h.owner_name})`).join(', ')}</div>}
                </div>
                {canManage && (
                  <Button variant="ghost" aria-label={`Change the use of ${g.model} at ${g.pci_address}`} onClick={() => setChanging(g)} data-tour="cluster-gpu-use">
                    Change use
                  </Button>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {changing && (
        <ChangeUse
          key={changing.id}
          gpu={changing}
          onClose={() => setChanging(undefined)}
          onSaved={(g) => {
            setChanging(undefined)
            setNotice(`The use of ${g.model} is saved.`)
            setFresh({ gpus: (cards ?? []).map((c) => (c.id === g.id ? g : c)) })
          }}
        />
      )}
    </section>
  )
}

const about = {
  off: 'No igloo gets this card.',
  shared: 'Several container igloos use it at once. They share its memory: nothing but a limit that Iglu checks keeps one from the memory of another.',
  mig: 'Each container igloo gets a slice with memory and cores of its own.',
  dedicated: 'One virtual machine gets the whole card. The node must keep it for that, with the vfio-pci driver.',
}

function ChangeUse({ gpu, onClose, onSaved }: { gpu: GPU; onClose: () => void; onSaved: (g: GPU) => void }) {
  const [mode, setMode] = useState(gpu.mode)
  const [profile, setProfile] = useState(gpu.mig_profile || gpu.mig_profiles[0] || '')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const held = gpu.held > 0
  const split = mode === 'mig'
  const save = () => {
    setBusy(true)
    setError('')
    sendJSON<GPU>('PUT', '/api/admin/gpus', { id: gpu.id, mode, mig_profile: split && profile ? profile : undefined }).then(onSaved, (e: unknown) => {
      setBusy(false)
      setError((e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Use of ${gpu.model}`}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button onClick={save} loading={busy} disabled={held} data-tour="cluster-gpu-save">
            Save use
          </Button>
        </>
      }
    >
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {held && <p className="notice">Igloos hold this card now. Stop them first, or drain {gpu.node}.</p>}
      <Select label="Use" value={mode} disabled={held} help={about[mode]} onChange={(e) => setMode(e.target.value as GPU['mode'])}>
        {(['off', 'shared', 'mig', 'dedicated'] as const)
          .filter((m) => m !== 'mig' || gpu.mig_capable)
          .map((m) => (
            <option key={m} value={m}>
              {useText[m]}
            </option>
          ))}
      </Select>
      {split &&
        (gpu.mig_profiles.length > 0 ? (
          <Select label="Size of a slice" value={profile} disabled={held} help="Cores and memory, as NVIDIA names them. The card is split into as many as fit." onChange={(e) => setProfile(e.target.value)}>
            {gpu.mig_profiles.map((p) => (
              <option key={p}>{p}</option>
            ))}
          </Select>
        ) : (
          <p className="page__hint">The card names its sizes once it can be split. Save this, then come back within a minute to pick one. Some cards need the node to restart first.</p>
        ))}
    </Dialog>
  )
}
