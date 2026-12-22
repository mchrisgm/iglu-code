import { useState } from 'react'
import { Link } from 'react-router'
import { getJSON, sendJSON } from '../api/client'
import { Button, Checkbox, EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { announceUnread, severityTone, type Notification, type NotificationKind } from './notificationView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

type Page = { notifications: Notification[]; unread: number; next_before?: string }

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** Everything Iglu told this person, newest first, and which kinds they hear about (spec §22). */
export function Notifications() {
  const load = useLoad(() => getJSON<Page>('/api/notifications'))
  const [page, setPage] = useState<Page>()
  const [older, setOlder] = useState<'idle' | 'busy' | 'failed'>('idle')
  const [marking, setMarking] = useState<'idle' | 'busy' | 'failed'>('idle')
  const shown = page ?? (load.status === 'ready' ? load.data : undefined)

  const markRead = (ids?: string[]) => {
    if (!shown) return Promise.resolve()
    return sendJSON<{ unread: number }>('POST', '/api/notifications/read', ids ? { ids } : {}).then(({ unread }) => {
      const now = new Date().toISOString()
      const hit = (n: Notification) => !n.read_at && (!ids || ids.includes(n.id))
      // From the newest page, so two marked quickly both stay read.
      setPage((p = shown) => ({ ...p, unread, notifications: p.notifications.map((n) => (hit(n) ? { ...n, read_at: now } : n)) }))
      announceUnread(unread)
    })
  }
  const markAll = () => {
    setMarking('busy')
    markRead().then(
      () => setMarking('idle'),
      () => setMarking('failed'),
    )
  }
  const showOlder = () => {
    if (!shown?.next_before) return
    setOlder('busy')
    getJSON<Page>(`/api/notifications?before=${encodeURIComponent(shown.next_before)}`).then(
      (more) => {
        setPage((p = shown) => ({ ...more, notifications: [...p.notifications, ...more.notifications] }))
        setOlder('idle')
      },
      () => setOlder('failed'),
    )
  }

  return (
    <main className="page">
      <h1>Notifications</h1>
      {!shown ? (
        load.status === 'error' ? (
          <ErrorState title="Can’t load your notifications" onRetry={load.retry}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading notifications" />
        )
      ) : shown.notifications.length === 0 ? (
        <EmptyState title="No notifications yet">When something needs your attention, such as a request to decide, it appears here.</EmptyState>
      ) : (
        <>
          <div className="notices__head">
            <p className="notice" role="status">
              {shown.unread === 0 ? 'All read' : `${shown.unread} unread`}
            </p>
            {shown.unread > 0 && (
              <Button onClick={markAll} loading={marking === 'busy'} data-tour="mark-all-read-button">
                Mark all read
              </Button>
            )}
          </div>
          {marking === 'failed' && (
            <p className="notice notice--error" role="alert">
              Unable to mark them read. Check your connection and try again.
            </p>
          )}
          <ul className="rows" aria-label="Notifications" data-tour="notifications-list">
            {shown.notifications.map((n) => (
              <NoticeRow key={n.id} notice={n} onRead={() => markRead([n.id])} />
            ))}
          </ul>
          {shown.next_before && (
            <div className="notices__head">
              <Button onClick={showOlder} loading={older === 'busy'}>
                Show older notifications
              </Button>
              {older === 'failed' && (
                <p className="notice notice--error" role="alert">
                  Unable to load older notifications. Check your connection and try again.
                </p>
              )}
            </div>
          )}
        </>
      )}
      <Kinds />
    </main>
  )
}

/** One notice. Opening its link marks it read. */
function NoticeRow({ notice: n, onRead }: { notice: Notification; onRead: () => Promise<void> }) {
  const unread = !n.read_at
  const mark = severityTone(n.severity)
  const read = () => {
    if (unread) onRead().catch(() => undefined) // the count corrects itself on the next load
  }
  return (
    <li className="rows__split">
      <div className="rows__grow">
        <div className="rows__title">
          {unread && <span className="notices__dot" aria-hidden="true" />}
          {n.link ? (
            <Link to={n.link} onClick={read}>
              {n.title}
            </Link>
          ) : (
            <span>{n.title}</span>
          )}
          {unread && <span className="visually-hidden">Unread</span>}
          {mark && <StatusBadge tone={mark.tone}>{mark.word}</StatusBadge>}
        </div>
        {n.body && <p className="rows__source">{n.body}</p>}
        <div className="rows__meta">
          <Time at={n.created_at}>{when(new Date(n.created_at))}</Time>
        </div>
      </div>
      {unread && (
        <Button variant="ghost" onClick={read} aria-label={`Mark “${n.title}” read`}>
          Mark read
        </Button>
      )}
    </li>
  )
}

/** The kinds of notice, each on unless muted. Critical kinds cannot be turned off. */
function Kinds() {
  const load = useLoad(() => getJSON<{ kinds: NotificationKind[] }>('/api/notifications/kinds'))
  const [muted, setMuted] = useState<Record<string, boolean>>({})
  const [failed, setFailed] = useState<string>()

  const toggle = (k: NotificationKind, on: boolean) => {
    setFailed(undefined)
    setMuted((m) => ({ ...m, [k.id]: !on }))
    sendJSON<void>('PUT', `/api/notifications/kinds/${encodeURIComponent(k.id)}`, { muted: !on }).catch(() => {
      setMuted((m) => ({ ...m, [k.id]: on }))
      setFailed(`Unable to change “${k.label}”. Check your connection and try again.`)
    })
  }

  return (
    <section aria-labelledby="kinds-heading" data-tour="notification-kinds">
      <h2 id="kinds-heading">What you hear about</h2>
      {load.status === 'loading' ? (
        <Skeleton label="Loading notification settings" />
      ) : load.status === 'error' ? (
        <ErrorState title="Can’t load your notification settings" onRetry={load.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : (
        <div className="checks" role="group" aria-labelledby="kinds-heading">
          {load.data.kinds.map((k) => (
            <Checkbox
              key={k.id}
              label={k.label}
              checked={!(muted[k.id] ?? k.muted)}
              disabled={k.critical}
              note={k.critical ? 'Always on: this is critical.' : undefined}
              onChange={(e) => toggle(k, e.target.checked)}
            />
          ))}
        </div>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </section>
  )
}
