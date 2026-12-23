import { getJSON } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { AgentRollouts } from './AgentRollouts'
import { FeatureFlags } from './FeatureFlags'
import { Markdown } from './TutorialPlayer'
import { migrationText, templateAgent, upgradeState, type UpgradeStatus, type UpgradeTemplate } from './upgradeView'
import { useLoad } from './useLoad'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const when = (at: string) => <Time at={at}>{dateTime.format(new Date(at))}</Time>

/** Admin → Upgrades: the releases in use, what the next one changes, past upgrades, the agent rollout and the features of each release channel (spec §15.4). */
export function Upgrades() {
  const loaded = useLoad(() => getJSON<UpgradeStatus>('/api/admin/upgrade/check'))
  return (
    <main className="page">
      <h1>Upgrades</h1>
      {loaded.status === 'loading' && <Skeleton label="Loading the releases" lines={8} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to upgrades">{loaded.error.detail || 'Reading them needs the upgrades.manage permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the releases" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && (
        <>
          <InUse status={loaded.data} />
          <Next next={loaded.data.next} />
          <Past upgrades={loaded.data.upgrades} />
          <AgentRollouts />
          <FeatureFlags />
        </>
      )}
    </main>
  )
}

/** Templates and the agent each was built with; one that is too old says so. */
function Templates({ templates }: { templates: UpgradeTemplate[] }) {
  return (
    <>
      {templates.map((t) => (
        <div key={`${t.id} ${t.version}`}>
          {templateAgent(t)} {t.supported === false && <StatusBadge tone="danger">Too old</StatusBadge>}
        </div>
      ))}
    </>
  )
}

function InUse({ status: s }: { status: UpgradeStatus }) {
  return (
    <section aria-labelledby="upgrades-now" data-tour="upgrades-now">
      <h2 id="upgrades-now">In use now</h2>
      <dl className="facts">
        <dt>Iglu servers</dt>
        <dd>{s.servers.length === 0 ? s.version : s.servers.map((one) => `${one.host}: ${one.version}`).join(', ')}</dd>
        <dt>Templates</dt>
        <dd>{s.templates.length === 0 ? 'No templates are registered.' : <Templates templates={s.templates} />}</dd>
        <dt>iglu-hostd</dt>
        <dd>{s.nodes.length === 0 ? 'No node has reported one yet.' : s.nodes.map((n) => `${n.node}: ${n.hostd}`).join(', ')}</dd>
      </dl>
    </section>
  )
}

function Next({ next }: { next: UpgradeStatus['next'] }) {
  return (
    <section aria-labelledby="upgrades-next" data-tour="upgrades-next">
      <h2 id="upgrades-next">{next ? `Next release: ${next.version}` : 'Next release'}</h2>
      {!next ? (
        <EmptyState title="No newer release was checked">
          Get the new release and run its <code>iglu-admin upgrade check</code> on an Iglu server. What it changes is then shown here.
        </EmptyState>
      ) : (
        <>
          <p className="page__hint">
            Checked {when(next.checked_at)}. To install it, run <code>iglu-admin upgrade run</code> on one server at a time.
          </p>
          {next.problems.length > 0 && (
            <div className="notice notice--error">
              <strong>It cannot be installed yet</strong>
              <ul>
                {next.problems.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            </div>
          )}
          <h3>To do by hand</h3>
          {next.steps.length === 0 ? (
            <p>Nothing.</p>
          ) : (
            <ul className="rows" aria-label="To do by hand">
              {next.steps.map((s) => (
                <li key={s.step}>
                  <div>{s.step}</div>
                  <div className="rows__meta">Since {s.version}</div>
                </li>
              ))}
            </ul>
          )}
          <h3>Release notes</h3>
          <ul className="rows" aria-label="Release notes">
            {next.notes.map((n) => (
              <li key={`${n.version} ${n.title}`}>
                <div className="rows__title">
                  <span>{n.title}</span>
                </div>
                <Markdown className="help__body" md={n.body} />
              </li>
            ))}
          </ul>
          <h3>Database</h3>
          {next.migrations.length === 0 ? (
            <p>It changes nothing in the database.</p>
          ) : (
            <ul className="rows" aria-label="Database migrations">
              {next.migrations.map((m) => (
                <li key={m.name}>
                  <div className="rows__long">
                    <code>{m.name}</code>
                  </div>
                  <div className="rows__meta">{migrationText(m.needs)}</div>
                </li>
              ))}
            </ul>
          )}
          <h3>What works with it</h3>
          <dl className="facts">
            <dt>Agents in use</dt>
            <dd>
              {next.agents.length === 0
                ? 'No igloo has reported one yet.'
                : next.agents.map((a) => (
                    <div key={`${a.version} ${a.protocol}`}>
                      {a.version}, in {a.igloos} {a.igloos === 1 ? 'igloo' : 'igloos'} {!a.supported && <StatusBadge tone="danger">Too old</StatusBadge>}
                    </div>
                  ))}
            </dd>
            <dt>Templates</dt>
            <dd>{next.templates.length === 0 ? 'No templates are registered.' : <Templates templates={next.templates} />}</dd>
          </dl>
        </>
      )}
    </section>
  )
}

function Past({ upgrades }: { upgrades: UpgradeStatus['upgrades'] }) {
  return (
    <section aria-labelledby="upgrades-past" data-tour="upgrades-past">
      <h2 id="upgrades-past">Past upgrades</h2>
      {upgrades.length === 0 ? (
        <EmptyState title="No upgrades yet">Each run of iglu-admin upgrade is listed here, with how it ended.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Past upgrades">
          {upgrades.map((u) => (
            <li key={`${u.host} ${u.started_at}`}>
              <div className="rows__title">
                <span>
                  {u.host}: {u.from ? `${u.from} to ${u.version}` : u.version}
                </span>
                <StatusBadge tone={upgradeState[u.state].tone}>{upgradeState[u.state].label}</StatusBadge>
              </div>
              <div className="rows__meta">
                <span>Started {when(u.started_at)}</span>
                {u.ended_at && <span>Ended {when(u.ended_at)}</span>}
              </div>
              {u.detail && <div className="rows__meta">{u.detail}</div>}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
