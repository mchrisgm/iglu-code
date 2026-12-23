import { useEffect, useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { drainText, hostdText, nodeLoadText, recoverText, nodeState, parseLabels, seenText, type ClusterNode, type ClusterNodes, type NodeIgloo, type Orphan } from './clusterView'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

/** Admin → Cluster: the Proxmox nodes, their state, labels and load (spec §15.3). */
export function Cluster() {
  const loaded = useLoad<ClusterNodes>(() => getJSON<ClusterNodes>('/api/admin/cluster'))
  const [editing, setEditing] = useState<ClusterNode>()
  const [notice, setNotice] = useState('')
  const [draining, setDraining] = useState<ClusterNode>()
  const [returning, setReturning] = useState<ClusterNode>()
  const [recovering, setRecovering] = useState<ClusterNode>()
  const [fresh, setFresh] = useState<ClusterNodes>()
  // While a node drains, the list is read again every 5 seconds; a failed read keeps the last one.
  const moving = !!(fresh ?? (loaded.status === 'ready' ? loaded.data : undefined))?.nodes.some((n) => n.state === 'draining' || !!n.recovering)
  useEffect(() => {
    if (!moving) return
    const timer = setInterval(() => getJSON<ClusterNodes>('/api/admin/cluster').then(setFresh, () => {}), 5000)
    return () => clearInterval(timer)
  }, [moving])
  const reload = () => {
    setFresh(undefined)
    loaded.retry()
  }
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        <h1>Cluster</h1>
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the cluster" lines={6} />
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the cluster">{loaded.error.detail || 'Reading it needs ops.live.view.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the cluster" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const { nodes, can_manage } = fresh ?? loaded.data
  return (
    <main className="page">
      <h1>Cluster</h1>
      <p className="page__hint">
        The Proxmox nodes igloos run on, read every minute. A node not seen for 2 minutes is offline. Labels such as gpu, windows or fast-disk decide which
        igloos a node may take.
      </p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {nodes.length === 0 ? (
        <EmptyState title="No nodes yet">Nodes appear here once Iglu has read the cluster, within a minute of connecting it in Settings → Proxmox.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Nodes" data-tour="cluster-nodes">
          {nodes.map((n) => {
            const state = nodeState(n.state)
            return (
              <li key={n.name} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{n.name}</span>
                    <StatusBadge tone={state.tone}>{state.label}</StatusBadge>
                  </div>
                  <div className="rows__meta">
                    <span>{nodeLoadText(n)}</span>
                    <span>{n.igloos === 0 ? 'No igloos' : `${n.running} of ${n.igloos} ${n.igloos === 1 ? 'igloo' : 'igloos'} running`}</span>
                    {n.gpus > 0 && <span>{n.gpus === 1 ? '1 GPU' : `${n.gpus} GPUs`}</span>}
                  </div>
                  <div className="rows__meta">
                    <span>Labels: {n.labels.length > 0 ? n.labels.join(', ') : 'none'}</span>
                    <span>Storage: {n.storage_ids.length > 0 ? n.storage_ids.join(', ') : 'none'}</span>
                    <span>{seenText(n.last_seen)}</span>
                    {hostdText(n) && <span>{hostdText(n)}</span>}
                  </div>
                  {n.state_reason && <div className="rows__meta">{n.state_reason}</div>}
                  {n.state === 'draining' && (
                    <div className="rows__meta" data-tour="cluster-drain-progress">
                      {drainText(n)}
                    </div>
                  )}
                  {n.state === 'offline' && n.igloos > 0 && (
                    <div className="rows__meta" data-tour="cluster-recover-progress">
                      {recoverText(n)}
                    </div>
                  )}
                </div>
                {can_manage && (
                  <div className="page__actions">
                    <Button variant="ghost" onClick={() => setEditing(n)} data-tour="cluster-labels">
                      Edit labels
                    </Button>
                    {n.state === 'active' && (
                      <Button variant="ghost" onClick={() => setDraining(n)} data-tour="cluster-drain">
                        Drain
                      </Button>
                    )}
                    {n.state === 'offline' && n.igloos > 0 && (
                      <Button variant="ghost" onClick={() => setRecovering(n)} data-tour="cluster-recover">
                        Recover igloos
                      </Button>
                    )}
                    {(n.state === 'draining' || n.state === 'maintenance') && (
                      <Button variant="ghost" onClick={() => setReturning(n)} data-tour="cluster-return">
                        Return to service
                      </Button>
                    )}
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {can_manage && <Orphans />}
      {editing && (
        <EditLabels
          key={editing.name}
          node={editing}
          onClose={() => setEditing(undefined)}
          onSaved={(n) => {
            setEditing(undefined)
            setNotice(`${n.name}’s labels are saved.`)
            reload()
          }}
        />
      )}
      {draining && (
        <NodeAction
          key={`drain-${draining.name}`}
          node={draining}
          kind="drain"
          onClose={() => setDraining(undefined)}
          onDone={(n) => {
            setDraining(undefined)
            setNotice(`${n.name} is draining. Its igloos are moving to other nodes.`)
            reload()
          }}
        />
      )}
      {recovering && (
        <Recover
          key={`recover-${recovering.name}`}
          node={recovering}
          onClose={() => setRecovering(undefined)}
          onDone={(text) => {
            setRecovering(undefined)
            setNotice(text)
            reload()
          }}
        />
      )}
      {returning && (
        <NodeAction
          key={`return-${returning.name}`}
          node={returning}
          kind="return"
          onClose={() => setReturning(undefined)}
          onDone={(n) => {
            setReturning(undefined)
            setNotice(`${n.name} is back in service.`)
            reload()
          }}
        />
      )}
    </main>
  )
}

/** Containers and VMs tagged iglu that no igloo owns, as Iglu's last start found them (spec §12.1). */
function Orphans() {
  const loaded = useLoad(() => getJSON<{ orphans: Orphan[] }>('/api/admin/igloos/orphans'))
  return (
    <section aria-labelledby="orphans" data-tour="cluster-orphans">
      <h2 id="orphans">Containers and virtual machines without an igloo</h2>
      <p className="page__hint">Tagged iglu on Proxmox, but no igloo owns them. Iglu looks when it starts and never deletes them: decide in Proxmox.</p>
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading containers and virtual machines" lines={1} />
      ) : loaded.status === 'error' ? (
        <ErrorState title="Unable to load this list" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : loaded.data.orphans.length === 0 ? (
        <p>None found when Iglu last started.</p>
      ) : (
        <ul className="rows" aria-label="Containers and virtual machines without an igloo">
          {loaded.data.orphans.map((o) => (
            <li key={o.vmid}>
              <div className="rows__title">{o.name || `Number ${o.vmid}`}</div>
              <div className="rows__meta">
                <span>
                  Number {o.vmid} on {o.node}
                </span>
                <span>Tags: {o.tags}</span>
                <span>{seenText(o.last_seen)}</span>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

/** Drain a node, with a reason, or return it to service (spec §15.3). */
function NodeAction({ node, kind, onClose, onDone }: { node: ClusterNode; kind: 'drain' | 'return'; onClose: () => void; onDone: (n: ClusterNode) => void }) {
  const [reason, setReason] = useState('')
  const [urgent, setUrgent] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [askSignIn, setAskSignIn] = useState(false)
  const drain = kind === 'drain'
  const go = () => {
    setBusy(true)
    setError('')
    const path = `/api/admin/cluster/nodes/${encodeURIComponent(node.name)}/${kind}`
    sendJSON<ClusterNode>('POST', path, drain ? { reason: reason.trim(), urgent } : undefined).then(onDone, (e: unknown) => {
      setBusy(false)
      if (e instanceof ApiError && e.code === 'step_up_required') setAskSignIn(true)
      else setError((e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.')
    })
  }
  return (
    <>
      <Dialog
        open
        onClose={onClose}
        title={drain ? `Drain ${node.name}` : `Return ${node.name} to service`}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button onClick={go} loading={busy} disabled={drain && !reason.trim()} data-tour={`cluster-${kind}-confirm`}>
              {drain ? 'Drain the node' : 'Return to service'}
            </Button>
          </>
        }
      >
        {error && (
          <p className="notice notice--error" role="alert">
            {error}
          </p>
        )}
        {drain ? (
          <>
            <p>
              New igloos stop going to this node. Stopped and saved igloos move off it now. Owners of running igloos are told, and 10 minutes later each one
              stops, moves and starts again on another node. Once nothing is left the node is in maintenance.
            </p>
            <TextField label="Reason" value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} help="Recorded in the audit log." />
            <Checkbox
              label="Move running igloos now"
              checked={urgent}
              onChange={(e) => setUrgent(e.target.checked)}
              note="Skips the 10-minute notice. Use it when the host is failing."
            />
          </>
        ) : (
          <p>Placement may use this node again. Igloos already moved stay where they are.</p>
        )}
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </>
  )
}

/** Recover a failed node's igloos, all or one, once the admin confirms it is off (spec §15.3). */
function Recover({ node, onClose, onDone }: { node: ClusterNode; onClose: () => void; onDone: (text: string) => void }) {
  const loaded = useLoad<{ igloos: NodeIgloo[] }>(() => getJSON(`/api/admin/cluster/nodes/${encodeURIComponent(node.name)}/igloos`))
  const [reason, setReason] = useState('')
  const [off, setOff] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [askSignIn, setAskSignIn] = useState(false)
  const ready = off && !!reason.trim()
  const go = (what: 'all' | NodeIgloo) => {
    setBusy(what === 'all' ? 'all' : what.id)
    setError('')
    const body = { powered_off: true, reason: reason.trim() }
    const path = what === 'all' ? `/api/admin/cluster/nodes/${encodeURIComponent(node.name)}/recover` : `/api/admin/igloos/${what.id}/recover`
    sendJSON('POST', path, body).then(
      () => onDone(what === 'all' ? `${node.name}’s igloos are being recovered on other nodes.` : `${what.name} is being recovered on another node.`),
      (e: unknown) => {
        setBusy('')
        if (e instanceof ApiError && e.code === 'step_up_required') setAskSignIn(true)
        else setError((e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.')
      },
    )
  }
  return (
    <>
      <Dialog
        open
        onClose={onClose}
        title={`Recover igloos from ${node.name}`}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button onClick={() => go('all')} loading={busy === 'all'} disabled={!ready || !!busy} data-tour="cluster-recover-all">
              Recover all
            </Button>
          </>
        }
      >
        {error && (
          <p className="notice notice--error" role="alert">
            {error}
          </p>
        )}
        <p>
          Each igloo is taken over by another node and started there. On shared storage it comes back with its disk as it was when the node failed; on the node’s
          own storage, from its newest backup. Anything not on disk, or since that backup, is lost, and owners see it. A quarantined igloo comes back only from shared storage, and stays stopped and quarantined.
        </p>
        <Checkbox
          label={`${node.name} is powered off`}
          checked={off}
          onChange={(e) => setOff(e.target.checked)}
          note="Check it at the server or its management board. A node that is only cut off still runs its igloos, and two copies would damage their disks."
        />
        <TextField label="Reason" value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} help="Recorded in the audit log." />
        {loaded.status === 'loading' && <Skeleton label="Loading its igloos" lines={3} />}
        {loaded.status === 'error' && <p className="notice notice--error">Its igloos could not be listed.</p>}
        {loaded.status === 'ready' && (
          <ul className="rows" aria-label={`Igloos on ${node.name}`}>
            {loaded.data.igloos.map((i) => (
              <li key={i.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">{i.name}</div>
                  <div className="rows__meta">
                    {i.owner_name} · last {i.status}
                  </div>
                </div>
                <Button variant="ghost" onClick={() => go(i)} loading={busy === i.id} disabled={!ready || !!busy}>
                  Recover
                </Button>
              </li>
            ))}
          </ul>
        )}
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </>
  )
}

function EditLabels({ node, onClose, onSaved }: { node: ClusterNode; onClose: () => void; onSaved: (n: ClusterNode) => void }) {
  const [text, setText] = useState(node.labels.join(', '))
  const [gpus, setGpus] = useState(String(node.gpus))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const parsed = parseLabels(text)
  const count = Number(gpus)
  const gpuError = Number.isInteger(count) && count >= 0 && count <= 64 ? '' : 'Enter a whole number from 0 to 64.'
  const save = () => {
    if ('error' in parsed || gpuError) return
    setBusy(true)
    setError('')
    sendJSON<ClusterNode>('PATCH', `/api/admin/cluster/nodes/${encodeURIComponent(node.name)}`, { labels: parsed.labels, gpus: count }).then(onSaved, (e: unknown) => {
      setBusy(false)
      setError((e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Labels of ${node.name}`}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button onClick={save} loading={busy} disabled={'error' in parsed || !!gpuError} data-tour="cluster-labels-save">
            Save labels
          </Button>
        </>
      }
    >
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <TextField
        label="Labels"
        help="Separate them with commas, such as gpu, fast-disk. no-vms keeps virtual machines off the node."
        value={text}
        error={'error' in parsed ? parsed.error : undefined}
        onChange={(e) => setText(e.target.value)}
      />
      <TextField label="GPUs" type="number" min={0} max={64} value={gpus} error={gpuError || undefined} onChange={(e) => setGpus(e.target.value)} />
    </Dialog>
  )
}
