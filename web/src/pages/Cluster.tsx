import { useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { nodeLoadText, nodeState, parseLabels, seenText, type ClusterNode, type ClusterNodes } from './clusterView'
import { useLoad } from './useLoad'

/** Admin → Cluster: the Proxmox nodes, their state, labels and load (spec §15.3). */
export function Cluster() {
  const loaded = useLoad<ClusterNodes>(() => getJSON<ClusterNodes>('/api/admin/cluster'))
  const [editing, setEditing] = useState<ClusterNode>()
  const [notice, setNotice] = useState('')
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
  const { nodes, can_manage } = loaded.data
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
                  </div>
                  {n.state_reason && <div className="rows__meta">{n.state_reason}</div>}
                </div>
                {can_manage && (
                  <div className="page__actions">
                    <Button variant="ghost" onClick={() => setEditing(n)} data-tour="cluster-labels">
                      Edit labels
                    </Button>
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {editing && (
        <EditLabels
          key={editing.name}
          node={editing}
          onClose={() => setEditing(undefined)}
          onSaved={(n) => {
            setEditing(undefined)
            setNotice(`${n.name}’s labels are saved.`)
            loaded.retry()
          }}
        />
      )}
    </main>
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
        help="Separate them with commas, such as gpu, fast-disk."
        value={text}
        error={'error' in parsed ? parsed.error : undefined}
        onChange={(e) => setText(e.target.value)}
      />
      <TextField label="GPUs" type="number" min={0} max={64} value={gpus} error={gpuError || undefined} onChange={(e) => setGpus(e.target.value)} />
    </Dialog>
  )
}
