import { useEffect, useState } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, sendOnce, type Me } from '../api/client'
import { Button, Checkbox, Dialog, StatusBadge, TextField } from '../components'
import { DrawerDataAndSites, DrawerSessions } from './LiveDrawerParts'
import { DrawerCharts, DrawerPorts, DrawerProcesses } from './DrawerStats'
import { Disk, Events } from './IglooPage'
import { statusTone, type IglooStatus } from './iglooView'
import { LiveLogs } from './LiveLogs'
import { kindText, liveStatus, primaryGroup, type LiveIgloo } from './liveView'
import { emitTutorialEvent } from './tutorialBus'
import { StepUp } from './StepUp'
import { SupportForm } from './SupportForm'
import type { LogChannel, Transport } from './useLive'
import { WorkspaceLogs } from './WorkspaceLogs'
import './igloo-page.css'

type Asked = 'message' | 'quarantine' | 'hold' | 'support'
type Action = 'start' | 'stop' | 'finish' | Asked

const confirmText: Record<Exclude<Action, Asked>, { label: string; text: (ig: LiveIgloo) => string; verb: string }> = {
  start: { label: 'Start', verb: 'Starting', text: (ig) => `${ig.name} starts with the size its settings ask for. ${ig.owner} can open it as soon as it is running.` },
  stop: { label: 'Stop', verb: 'Stopping', text: (ig) => `Running programs in ${ig.name} stop. Its disk is kept, so ${ig.owner}’s files are safe, and they can start it again.` },
  finish: {
    label: 'Save and stop',
    verb: 'Saving',
    text: (ig) => `${ig.name} is saved as a save point and stops, so it holds no processors or memory. Work not pushed to a repository is kept in the save point. ${ig.owner} resumes it with Start.`,
  },
}

/** One igloo in the live console: its facts, row actions, charts, disk, events and logs (spec §19.5). */
export function LiveDrawer({ igloo: ig, permissions, logs, transport, onClose }: { igloo: LiveIgloo; permissions: string[]; logs: LogChannel; transport: Transport; onClose: () => void }) {
  const [doing, setDoing] = useState<Action>()
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState<string>()
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [text, setText] = useState('')
  const [stopToo, setStopToo] = useState(false)
  const [send] = useState(sendOnce)
  const running = ig.status === 'running'
  const startable = ig.status === 'stopped' || ig.status === 'saved'
  const quarantinable = (permissions.includes('igloos.quarantine') || permissions.includes('igloos.control')) && !ig.quarantined && ig.status !== 'deleting'
  const holdable = permissions.includes('igloos.legal_hold')
  const me = useOutletContext<Me | undefined>()
  const supportable = permissions.includes('igloos.support_access') && ig.ownerId !== me?.id && !ig.quarantined && ig.status !== 'deleting'
  useEffect(() => emitTutorialEvent({ event: 'dialog.opened', data: { dialog: 'live-drawer' } }), [])

  const fail = (fallback: string) => (error: unknown) => {
    setBusy(false)
    const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
    if (code === 'step_up_required') setAskSignIn(true)
    else setFailed(detail || fallback)
  }
  const act = (what: Exclude<Action, Asked>) => {
    setBusy(true)
    setFailed(undefined)
    // An admin cannot push someone else's work, so saving keeps it rather than refusing.
    const body = what === 'finish' ? { save_anyway: true } : undefined
    send('POST', `/api/igloos/${ig.id}/${what}`, body).then(() => {
      setBusy(false)
      setDoing(undefined)
      setNotice(`${confirmText[what].verb} ${ig.name}. The table shows when it has finished.`)
    }, fail(`Unable to ${confirmText[what].label.toLowerCase()} ${ig.name}. Check your connection and try again.`))
  }
  const message = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<{ delivered: boolean }>('POST', `/api/admin/igloos/${ig.id}/message`, { text: text.trim() }).then((r) => {
      setBusy(false)
      setDoing(undefined)
      setText('')
      setNotice(r.delivered ? `${ig.owner} has your message.` : `Not delivered: ${ig.owner} has muted messages from administrators, or cannot sign in.`)
    }, fail('Unable to send the message. Check your connection and try again.'))
  }

  // The box starts as quarantine.stop_by_default says; unticked if that can't be read.
  const openQuarantine = () => {
    setDoing('quarantine')
    getJSON<{ stop_by_default: boolean }>('/api/admin/quarantine').then((d) => setStopToo(d.stop_by_default), () => {})
  }
  const quarantine = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<{ problems?: string[] }>('POST', `/api/admin/igloos/${ig.id}/quarantine`, { reason: text.trim(), stop: stopToo }).then((q) => {
      setBusy(false)
      setDoing(undefined)
      setText('')
      const problems = q.problems ?? []
      setNotice(`${ig.name} is quarantined.${problems.length ? ` Some steps need a look: ${problems.join('; ')}.` : ''} Operations lists it with its release and hold controls.`)
    }, fail(`Unable to quarantine ${ig.name}. Check your connection and try again.`))
  }

  // Legal hold (spec §19.5 row actions): put on with a reason, or taken off.
  const hold = (on: boolean) => {
    setBusy(true)
    setFailed(undefined)
    sendJSON(on ? 'PUT' : 'DELETE', `/api/admin/igloos/${ig.id}/legal-hold`, on ? { reason: text.trim() } : undefined).then(() => {
      setBusy(false)
      setDoing(undefined)
      setText('')
      setNotice(on ? `${ig.name} is on legal hold. It can’t be deleted and its save points are kept.` : `${ig.name} is no longer on legal hold.`)
    }, (e: unknown) => {
      // Removing a hold always waits for a second admin; the client has already opened that request.
      if (e instanceof ApiError && e.code === 'change_proposed') {
        setBusy(false)
        setNotice('Sent for approval. The hold comes off when a second admin approves it.')
      } else fail(`Unable to change the legal hold on ${ig.name}. Check your connection and try again.`)(e)
    })
  }

  if (askSignIn) return <StepUp open onClose={() => setAskSignIn(false)} />
  return (
    <Dialog open onClose={onClose} title={ig.name} size="large">
      <div className="live-drawer" data-tour="live-drawer">
        <p className="live-drawer__facts">
          <StatusBadge tone={statusTone(ig.status as IglooStatus) ?? 'neutral'}>{liveStatus(ig.status)}</StatusBadge>
          {ig.practice && <StatusBadge tone="info">Practice</StatusBadge>}
          <span>
            {[`${ig.owner}${primaryGroup(ig) ? ` (${primaryGroup(ig)})` : ''}`, kindText(ig.kind), ig.template && `${ig.template} ${ig.version}`, ig.node && `${ig.node}${ig.ip ? ` ${ig.ip}` : ''}`]
              .filter(Boolean)
              .join(' · ')}
          </span>
          <Link to={`/igloos/${ig.id}`}>Open the igloo’s page</Link>
        </p>
        <div className="page__actions" role="group" aria-label="Actions" data-tour="live-actions">
          {startable && <Button onClick={() => setDoing('start')}>Start</Button>}
          {running && <Button onClick={() => setDoing('finish')}>Save and stop</Button>}
          {running && <Button onClick={() => setDoing('stop')}>Stop</Button>}
          <Button onClick={() => setDoing('message')}>Message the owner</Button>
          {supportable && (
            <Button onClick={() => setDoing('support')} data-tour="live-support-access">
              Support access
            </Button>
          )}
          {holdable && !ig.legalHold && (
            <Button onClick={() => setDoing('hold')} data-tour="live-legal-hold">
              Legal hold
            </Button>
          )}
          {holdable && ig.legalHold && !ig.quarantined && (
            <Button loading={busy && doing === undefined} onClick={() => hold(false)} data-tour="live-legal-hold">
              Remove legal hold
            </Button>
          )}
          {quarantinable && (
            <Button variant="danger" onClick={openQuarantine} data-tour="live-quarantine">
              Quarantine
            </Button>
          )}
        </div>
        {notice && (
          <p className="notice" role="status">
            {notice}
          </p>
        )}
        {doing === 'quarantine' && (
          <form
            className="live-drawer__confirm"
            aria-labelledby="live-quarantine"
            onSubmit={(e) => {
              e.preventDefault()
              quarantine()
            }}
          >
            <h3 id="live-quarantine">Quarantine {ig.name}?</h3>
            <p>
              Its network is cut to everything but Iglu’s agent, its secrets are removed and a forensic save point is taken. It is put on legal hold, and {ig.owner} sees that it is under review and can’t open, start, delete or
              share it. Only security or an admin can release it. This is recorded in the audit log.
            </p>
            <TextField label="Reason" value={text} maxLength={500} required onChange={(e) => setText(e.target.value)} autoComplete="off" />
            <Checkbox label="Also stop it and take a second save point once it has stopped" checked={stopToo} onChange={(e) => setStopToo(e.target.checked)} />
            <div className="page__actions">
              <Button type="button" onClick={() => setDoing(undefined)}>
                Cancel
              </Button>
              <Button variant="danger" type="submit" loading={busy} disabled={!text.trim()}>
                Quarantine
              </Button>
            </div>
          </form>
        )}
        {doing === 'hold' && (
          <form
            className="live-drawer__confirm"
            aria-labelledby="live-hold"
            onSubmit={(e) => {
              e.preventDefault()
              hold(true)
            }}
          >
            <h3 id="live-hold">Put {ig.name} on legal hold?</h3>
            <p>Nobody can delete it and its save points are not pruned until the hold is removed. {ig.owner} can still use it. This is recorded in the audit log.</p>
            <TextField label="Reason" value={text} maxLength={500} required onChange={(e) => setText(e.target.value)} autoComplete="off" />
            <div className="page__actions">
              <Button type="button" onClick={() => setDoing(undefined)}>
                Cancel
              </Button>
              <Button variant="primary" type="submit" loading={busy} disabled={!text.trim()}>
                Put on legal hold
              </Button>
            </div>
          </form>
        )}
        {doing && doing !== 'message' && doing !== 'quarantine' && doing !== 'hold' && doing !== 'support' && (
          <section className="live-drawer__confirm" aria-labelledby="live-confirm">
            <h3 id="live-confirm">
              {confirmText[doing].label} {ig.name}?
            </h3>
            <p>{confirmText[doing].text(ig)} This is recorded in the audit log.</p>
            <div className="page__actions">
              <Button onClick={() => setDoing(undefined)}>Cancel</Button>
              <Button variant="primary" loading={busy} onClick={() => act(doing)}>
                {confirmText[doing].label}
              </Button>
            </div>
          </section>
        )}
        {doing === 'message' && (
          <form
            className="live-drawer__confirm"
            aria-labelledby="live-message"
            onSubmit={(e) => {
              e.preventDefault()
              message()
            }}
          >
            <h3 id="live-message">Message {ig.owner}</h3>
            <TextField
              label="Message"
              help={`${ig.owner} sees it in their notifications with your name, linked to ${ig.name}. Up to 1,000 characters.`}
              value={text}
              maxLength={1000}
              onChange={(e) => setText(e.target.value)}
              autoComplete="off"
            />
            <div className="page__actions">
              <Button type="button" onClick={() => setDoing(undefined)}>
                Cancel
              </Button>
              <Button variant="primary" type="submit" loading={busy} disabled={!text.trim()}>
                Send
              </Button>
            </div>
          </form>
        )}
        {doing === 'support' && (
          <SupportForm
            igloo={ig}
            workspace={!!me?.emergency_changes}
            secret={permissions.includes('forensics.export')}
            onClose={() => setDoing(undefined)}
            onSignIn={() => setAskSignIn(true)}
            onSent={() => {
              setDoing(undefined)
              setNotice('Sent for approval. Once a second admin approves it, the igloo is under Shared with me for the time you asked for.')
            }}
          />
        )}
        {failed && (
          <p className="notice notice--error" role="alert">
            {failed}
          </p>
        )}
        <DrawerCharts id={ig.id} running={running} />
        <div className="igloo-page__columns">
          <DrawerSessions igloo={ig} permissions={permissions} />
          {running && <DrawerPorts id={ig.id} />}
        </div>
        <DrawerDataAndSites igloo={ig} permissions={permissions} />
        <div className="igloo-page__columns">
          <Disk id={ig.id} running={running} />
          <Events id={ig.id} />
        </div>
        {running && permissions.includes('ops.logs.read_workspace') && <DrawerProcesses id={ig.id} />}
        <LiveLogs logs={logs} transport={transport} permissions={permissions} igloo={ig.id} />
        {permissions.includes('ops.logs.read_workspace') && <WorkspaceLogs igloo={ig} permissions={permissions} />}
      </div>
    </Dialog>
  )
}
