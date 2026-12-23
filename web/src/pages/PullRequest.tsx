import { useState } from 'react'
import { ApiError, sendOnce } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, Icon } from '../components'
import type { Igloo, IglooStatus } from './iglooView'
import { behind, closedText, type IglooPR } from './prView'
import { Unsaved } from './SavePoints'
import './dashboard.css'

type UnsavedRepo = components['schemas']['UnsavedRepo']

/** "PR #123", linking to the pull request (spec §11.2). */
export function PRBadge({ pr }: { pr: IglooPR }) {
  return (
    <a className="badge badge--info badge--link" href={pr.url} target="_blank" rel="noopener noreferrer" data-tour="igloo-pr">
      <Icon name="open" />
      PR #{pr.number}
      <span className="visually-hidden">: {pr.title}, opens in a new tab</span>
    </a>
  )
}

/** The button that was pressed is gone, so what became of it takes the focus. */
const focus = (el: HTMLElement | null) => el?.focus()

type Props = {
  igloo: Igloo
  /** Its status now, where that is known sooner than the igloo is. */
  status?: IglooStatus
  owner: boolean
  onChanged: (i: Igloo) => void
  /** Asks to confirm deleting it, where the page has that dialog. */
  onDelete?: () => void
}

/** What the igloo's pull request asks of its owner (spec §11.2): newer commits to bring in, or that it closed and the igloo goes. */
export function PRNotice({ igloo, status = igloo.status, owner, onChanged, onDelete }: Props) {
  const [doing, setDoing] = useState<'update' | 'keep'>()
  const [problem, setProblem] = useState('')
  const [unsaved, setUnsaved] = useState<UnsavedRepo[]>()
  const [kept, setKept] = useState(false)
  const [send] = useState(sendOnce)
  const { pr } = igloo
  if (!pr)
    return kept ? (
      <p className="notice" role="status" tabIndex={-1} ref={focus} data-tour="igloo-pr-kept">
        {igloo.name} is a normal igloo now. Iglu won’t delete it because of its pull request.
      </p>
    ) : null
  const closed = closedText(pr, status, new Date())
  if (!closed && !behind(pr, status)) return null

  const act = (what: 'update' | 'keep', anyway?: boolean) => {
    setDoing(what)
    setProblem('')
    send<Igloo>('POST', `/api/igloos/${igloo.id}/pr/${what}`, anyway === undefined ? undefined : { anyway })
      .then(
        (i) => {
          setUnsaved(undefined)
          setKept(what === 'keep')
          onChanged(i)
        },
        (e: ApiError) => {
          if (e.code === 'unsaved_work' && Array.isArray(e.details.repos)) return setUnsaved(e.details.repos as UnsavedRepo[])
          setProblem((e.status && e.detail) || `Unable to ${what} ${igloo.name}. Check your connection and try again.`)
        },
      )
      .finally(() => setDoing(undefined))
  }
  const trouble = problem && (
    <p className="notice notice--error" role="alert">
      {problem}
    </p>
  )
  return (
    <>
      <div className="notice igloo__waiting" role="status" data-tour="igloo-pr-notice">
        <p>{closed || `Pull request #${pr.number} has newer commits.`}</p>
        {owner && (
          <div className="page__actions">
            {closed ? (
              <>
                <Button loading={doing === 'keep'} onClick={() => act('keep')} aria-label={`Keep ${igloo.name}`} data-tour="igloo-pr-keep">
                  Keep
                </Button>
                {onDelete && (
                  <Button variant="ghost" onClick={onDelete} aria-label={`Delete ${igloo.name}`} data-tour="igloo-pr-delete">
                    Delete
                  </Button>
                )}
              </>
            ) : (
              <Button loading={doing === 'update'} onClick={() => act('update', false)} data-tour="igloo-pr-update">
                Update to latest
              </Button>
            )}
          </div>
        )}
      </div>
      {!unsaved && trouble}
      {unsaved && (
        <Dialog
          open
          onClose={() => setUnsaved(undefined)}
          title={`Update ${igloo.name} and lose work?`}
          footer={
            <>
              <Button onClick={() => setUnsaved(undefined)}>Don’t update</Button>
              <Button variant="danger" loading={doing === 'update'} onClick={() => act('update', true)} data-tour="igloo-pr-discard">
                Discard and update
              </Button>
            </>
          }
        >
          <Unsaved
            repos={unsaved}
            advice={`Updating deletes the changed files, and commits on the pull request’s branch that are not pushed. Other branches and stashes stay. This cannot be undone, so push first what you want to keep.`}
          />
          {trouble}
        </Dialog>
      )}
    </>
  )
}
