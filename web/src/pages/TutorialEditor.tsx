import { useEffect, useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendFile, sendJSON, type Me } from '../api/client'
import { Button, Checkbox, Dialog, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { ExportLinks } from './History'
import { stepUp } from './roleDraft'
import { PersonPicker } from './PersonPicker'
import { StepUp } from './StepUp'
import { Markdown } from './TutorialPlayer'
import { audienceWords, blankDocument, blankStep, cleaned, copyOf, forPersona, imageURL, moveStep, previewPersonas, problems, type AdminTutorial, type AdminTutorialSummary, type DocumentStep, type TutorialDocument } from './tutorialEditView'
import { startPick, takePick } from './tutorialPick'
import { useLoad } from './useLoad'
import { StepVideo } from './StepVideo'
import './tutorialEditor.css'

const path = '/api/admin/tutorials'
type Library = { tutorials: AdminTutorialSummary[]; events: string[]; audiences: string[] }

const back = (
  <Link to="/admin/learning/tutorials" className="page__back">
    All tutorials
  </Link>
)

/**
 * Admin → Learning → a tutorial (spec §29.3 authoring): a form for the
 * tutorial and its steps, a picker that records an element’s data-tour id by
 * clicking it on the real page, the events a step can wait for, a quiz
 * builder, and a preview as each persona. Built-in tutorials open read-only,
 * to duplicate.
 */
export function TutorialEditor() {
  const { id } = useParams()
  const [params] = useSearchParams()
  const from = params.get('from') ?? ''
  // A new tutorial and the one it becomes once saved are different pages.
  return <Load key={id ?? `new:${from}`} id={id} from={from} />
}

function Load({ id, from }: { id?: string; from: string }) {
  const loaded = useLoad(async () => {
    const library = await getJSON<Library>(path)
    const source = id ? await getJSON<AdminTutorial>(`${path}/${encodeURIComponent(id)}`) : from ? await getJSON<AdminTutorial>(`${path}/${encodeURIComponent(from)}`) : undefined
    return { library, source }
  })
  if (loaded.status === 'loading')
    return (
      <main className="page">
        {back}
        <Skeleton label="Loading the tutorial" lines={10} />
      </main>
    )
  if (loaded.status === 'error')
    return (
      <main className="page">
        {back}
        {loaded.error.status === 404 ? (
          <ErrorState title="No such tutorial">It may have been deleted.</ErrorState>
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to tutorials">Writing tutorials needs the learning.manage permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the tutorial" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  const { library, source } = loaded.data
  const taken = library.tutorials.map((t) => t.id)
  if (id && source?.builtin) return <BuiltIn tutorial={source} />
  const start = id ? source!.document : source ? copyOf(source.document, taken) : blankDocument()
  return <Editor key={id ?? `new-${from}`} existing={id ? source : undefined} start={start} library={library} onSaved={loaded.retry} />
}

/** A built-in tutorial: read it, preview it, duplicate it. */
function BuiltIn({ tutorial }: { tutorial: AdminTutorial }) {
  const doc = tutorial.document
  return (
    <main className="page page--wide">
      {back}
      <div className="page__section-header">
        <h1>{doc.title}</h1>
        <Link to={`/admin/learning/tutorials/new?from=${encodeURIComponent(doc.id)}`} className="btn btn--primary" data-tour="tutorial-duplicate">
          Duplicate to change it
        </Link>
      </div>
      <p className="page__hint">Built in, so Iglu’s upgrades can update it. Duplicate it to make your own version.</p>
      <Preview doc={doc} />
    </main>
  )
}

function keptDraft(value: unknown): TutorialDocument | undefined {
  const d = value as TutorialDocument | undefined
  return d && typeof d.id === 'string' && Array.isArray(d.steps) ? d : undefined
}

function Editor({ existing, start, library, onSaved }: { existing?: AdminTutorial; start: TutorialDocument; library: Library; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname, search } = useLocation()
  const [kept] = useState(() => keptDraft(stepUp.take(sessionStorage, pathname)))
  const [picked] = useState(() => takePick(sessionStorage, pathname + search))
  const [doc, setDoc] = useState<TutorialDocument>(() => picked ?? kept ?? structuredClone(start))
  const [shown, setShown] = useState(false) // problems show once saving was tried
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [selected, setSelected] = useState(0)
  const found = problems(doc)
  const bad = (key: string) => (shown ? found[key] : undefined)
  const edit = (patch: Partial<TutorialDocument>) => setDoc({ ...doc, ...patch })
  const editStep = (i: number, patch: Partial<DocumentStep>) => edit({ steps: doc.steps.map((s, n) => (n === i ? { ...s, ...patch } : s)) })
  const others = library.tutorials.filter((t) => t.id !== doc.id)

  const failed = (e: unknown) => {
    setSaving(false)
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    setError(failure)
  }
  const save = () => {
    setShown(true)
    if (Object.keys(found).length > 0) return
    setSaving(true)
    setError(undefined)
    const body = cleaned(doc)
    const request = existing
      ? sendJSON<AdminTutorial>('PUT', `${path}/${encodeURIComponent(existing.id)}`, { document: body, revision: existing.revision })
      : sendJSON<AdminTutorial>('POST', path, { document: body })
    request.then((saved) => {
      setSaving(false)
      if (!existing) return navigate(`/admin/learning/tutorials/${encodeURIComponent(saved.id)}`, { replace: true })
      onSaved()
    }, failed)
  }
  const remove = () => {
    if (!existing) return
    setSaving(true)
    sendJSON('DELETE', `${path}/${encodeURIComponent(existing.id)}`).then(() => navigate('/admin/learning/tutorials'), (e: unknown) => {
      setDeleting(false)
      failed(e)
    })
  }

  return (
    <main className="page page--wide">
      {back}
      <div className="page__section-header">
        <h1>{existing ? existing.document.title : 'New tutorial'}</h1>
        {existing && (
          <span className="page__actions">
            <Link to={`/admin/learning/tutorials/${encodeURIComponent(existing.id)}/history`} className="btn btn--ghost" data-tour="tutorial-history">
              History
            </Link>
            {me.permissions.includes('config.export') && <ExportLinks kind="tutorials" id={existing.id} />}
            <Button variant="danger" onClick={() => setDeleting(true)} data-tour="tutorial-delete">
              Delete
            </Button>
          </span>
        )}
      </div>
      {kept && (
        <p className="notice" role="status">
          You’re signed in again. Your changes are back: check them and save.
        </p>
      )}
      {error?.code === 'change_proposed' && (
        <p className="notice" role="status">
          Sent for approval. It is published when a second person approves it. <Link to="/admin/changes">See change requests</Link>
        </p>
      )}
      {error && error.code !== 'change_proposed' && error.code !== 'step_up_required' && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      <div className="tutorial-editor">
        <div className="tutorial-editor__form" data-tour="tutorial-form">
          <section aria-labelledby="tutorial-about" className="page__form">
            <h2 id="tutorial-about">About</h2>
            <TextField label="Title" value={doc.title} maxLength={120} onChange={(e) => edit({ title: e.target.value })} error={bad('title')} required />
            <TextField
              label="ID"
              value={doc.id}
              maxLength={60}
              spellCheck={false}
              disabled={!!existing}
              help={existing ? 'An id cannot change. Duplicate the tutorial to use another.' : 'Lower-case words joined by hyphens. Policies name the tutorial by it.'}
              onChange={(e) => edit({ id: e.target.value })}
              error={bad('id')}
              required
            />
            <TextField label="Summary" value={doc.summary ?? ''} maxLength={500} help="Optional. One sentence shown on Learn." onChange={(e) => edit({ summary: e.target.value })} />
            <div className="tutorial-editor__pair">
              <TextField label="Minutes" type="number" min={1} max={120} value={doc.duration_min} onChange={(e) => edit({ duration_min: Number(e.target.value) })} error={bad('duration_min')} />
              <TextField
                label="Version"
                type="number"
                min={1}
                value={doc.version}
                help="Raise it for a change people who passed must take again."
                onChange={(e) => edit({ version: Number(e.target.value) })}
                error={bad('version')}
              />
            </div>
            <fieldset className="tutorial-editor__choices" aria-describedby={bad('audience') ? 'audience-error' : undefined}>
              <legend>Written for</legend>
              {library.audiences.map((a) => (
                <Checkbox
                  key={a}
                  label={audienceWords[a] ?? a}
                  checked={doc.audience.includes(a)}
                  onChange={(e) => edit({ audience: e.target.checked ? [...doc.audience, a] : doc.audience.filter((x) => x !== a) })}
                />
              ))}
              {bad('audience') && (
                <p id="audience-error" className="field__error">
                  {bad('audience')}
                </p>
              )}
            </fieldset>
            <Prerequisites doc={doc} others={others} onChange={(prerequisites) => edit({ prerequisites })} />
            <Checkbox label="Can run on a practice igloo" checked={!!doc.practice} onChange={(e) => edit({ practice: e.target.checked })} />
            <Code
              label="Offered when"
              help="Optional. A CEL expression over the person’s entitlements, such as hosting.enabled == true. Empty offers it to everyone it is written for."
              value={doc.requires ?? ''}
              onChange={(requires) => edit({ requires })}
            />
            <TextField
              label="Pass mark (%)"
              type="number"
              min={0}
              max={100}
              value={doc.pass_mark ?? ''}
              help="Optional. The share of quiz answers needed to pass; 80 when empty."
              onChange={(e) => edit({ pass_mark: e.target.value === '' ? undefined : Number(e.target.value) })}
            />
          </section>
          <section aria-labelledby="tutorial-steps">
            <h2 id="tutorial-steps">Steps</h2>
            {bad('steps') && <p className="field__error">{bad('steps')}</p>}
            <ol className="tutorial-editor__steps">
              {doc.steps.map((s, i) => (
                <StepForm
                  key={i}
                  index={i}
                  step={s}
                  count={doc.steps.length}
                  events={library.events}
                  bad={(k) => bad(`step${i}.${k}`)}
                  selected={selected === i}
                  onSelect={() => setSelected(i)}
                  onChange={(patch) => editStep(i, patch)}
                  onMove={(delta) => {
                    edit({ steps: moveStep(doc.steps, i, delta) })
                    setSelected(i + delta)
                  }}
                  onRemove={() => {
                    edit({ steps: doc.steps.filter((_, n) => n !== i) })
                    setSelected(0)
                  }}
                  onPick={() => {
                    startPick(sessionStorage, { returnTo: pathname + search, step: i, draft: doc })
                    navigate(s.route || '/')
                  }}
                />
              ))}
            </ol>
            <Button
              icon="plus"
              disabled={doc.steps.length >= 50}
              onClick={() => {
                edit({ steps: [...doc.steps, blankStep()] })
                setSelected(doc.steps.length)
              }}
              data-tour="tutorial-add-step"
            >
              Add a step
            </Button>
          </section>
        </div>
        <Preview doc={doc} step={selected} />
      </div>
      <div className="savebar" role="region" aria-label="Unsaved tutorial">
        <span>{shown && Object.keys(found).length > 0 ? 'Fix the marked fields to publish' : existing ? 'Saving publishes a new version' : 'Not published yet'}</span>
        <Button onClick={() => navigate('/admin/learning/tutorials')}>Cancel</Button>
        <Button variant="primary" loading={saving} onClick={save} data-tour="tutorial-save">
          Publish
        </Button>
      </div>
      <Dialog
        open={deleting}
        title={`Delete ${existing?.document.title ?? 'this tutorial'}?`}
        onClose={() => setDeleting(false)}
        footer={
          <>
            <Button onClick={() => setDeleting(false)}>Keep it</Button>
            <Button variant="danger" loading={saving} onClick={remove} data-tour="tutorial-delete-confirm">
              Delete
            </Button>
          </>
        }
      >
        <p>People stop seeing it on Learn. What they did in it is kept, so publishing it again under the same id finds them where they were.</p>
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={doc} />
    </main>
  )
}

function Prerequisites({ doc, others, onChange }: { doc: TutorialDocument; others: AdminTutorialSummary[]; onChange: (ids: string[]) => void }) {
  const chosen = doc.prerequisites ?? []
  return (
    <div className="field">
      <Select label="Take first" value="" onChange={(e) => e.target.value && onChange([...chosen, e.target.value])}>
        <option value="">Add a tutorial to take first…</option>
        {others
          .filter((t) => !chosen.includes(t.id))
          .map((t) => (
            <option key={t.id} value={t.id}>
              {t.title}
            </option>
          ))}
      </Select>
      {chosen.length > 0 && (
        <ul className="tutorial-editor__chips" aria-label="Tutorials to take first">
          {chosen.map((p) => (
            <li key={p}>
              {others.find((t) => t.id === p)?.title ?? p}
              <Button variant="ghost" icon="close" aria-label={`Remove ${p}`} onClick={() => onChange(chosen.filter((x) => x !== p))} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

/** A multi-line field for markdown or an expression. */
function Code({ label, help, value, onChange, rows = 2, error }: { label: string; help: string; value: string; onChange: (v: string) => void; rows?: number; error?: string }) {
  const id = useId()
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <textarea
        id={id}
        className="field__input field__input--area"
        rows={rows}
        value={value}
        spellCheck={rows > 2}
        aria-describedby={`${id}-help`}
        aria-invalid={error ? true : undefined}
        onChange={(e) => onChange(e.target.value)}
      />
      <p id={`${id}-help`} className={error ? 'field__error' : 'field__help'}>
        {error ?? help}
      </p>
    </div>
  )
}

type StepProps = {
  index: number
  step: DocumentStep
  count: number
  events: string[]
  bad: (key: string) => string | undefined
  selected: boolean
  onSelect: () => void
  onChange: (patch: Partial<DocumentStep>) => void
  onMove: (delta: number) => void
  onRemove: () => void
  onPick: () => void
}

function StepForm({ index, step, count, events, bad, selected, onSelect, onChange, onMove, onRemove, onPick }: StepProps) {
  const n = index + 1
  const event = step.complete_when?.event ?? ''
  const values = Object.entries(step.complete_when ?? {}).filter(([k]) => k !== 'event')
  const setValues = (pairs: [string, string][]) => onChange({ complete_when: event ? { event, ...Object.fromEntries(pairs) } : undefined })
  return (
    <li className={`tutorial-editor__step${selected ? ' tutorial-editor__step--selected' : ''}`} onFocus={onSelect} data-tour={`tutorial-step-${n}`}>
      <div role="group" aria-labelledby={`step-head-${n}`} className="tutorial-editor__step-body">
      <div className="tutorial-editor__step-head">
        <h3 id={`step-head-${n}`}>Step {n}</h3>
        <span className="page__actions">
          <Button variant="ghost" aria-label={`Move step ${n} up`} disabled={index === 0} onClick={() => onMove(-1)}>
            Up
          </Button>
          <Button variant="ghost" aria-label={`Move step ${n} down`} disabled={index === count - 1} onClick={() => onMove(1)}>
            Down
          </Button>
          <Button variant="ghost" icon="close" aria-label={`Remove step ${n}`} disabled={count === 1} onClick={onRemove} />
        </span>
      </div>
      <TextField label="Title" value={step.title} maxLength={200} onChange={(e) => onChange({ title: e.target.value })} error={bad('title')} />
      <Code
        label="Text"
        rows={4}
        help="Markdown: **bold** and `code`. Variables such as {{user.first_name}} are filled in for each person."
        value={step.body ?? ''}
        onChange={(body) => onChange({ body })}
      />
      <StepImage step={step} n={n} error={bad('image_alt')} onChange={onChange} />
      <TextField label="Video address" value={step.video ?? ''} maxLength={500} help="An https address on one of your firm’s video hosts." onChange={(e) => onChange({ video: e.target.value })} error={bad('video')} data-tour={`tutorial-video-${n}`} />
      {step.video && (
        <Code label="The video in words" rows={4} value={step.video_caption ?? ''} help="Captions or a transcript, for people who cannot see or hear it." onChange={(v) => onChange({ video_caption: v })} error={bad('video_caption')} />
      )}
      <div className="tutorial-editor__pair">
        <TextField label="Page" value={step.route ?? ''} maxLength={200} spellCheck={false} help="Optional, such as /learn." onChange={(e) => onChange({ route: e.target.value })} error={bad('route')} />
        <div className="tutorial-editor__target">
          <TextField
            label="Points at"
            value={step.target ?? ''}
            maxLength={80}
            spellCheck={false}
            help="The element’s data-tour id."
            onChange={(e) => onChange({ target: e.target.value })}
          />
          <Button onClick={onPick} data-tour={`tutorial-pick-${n}`}>
            Pick on the page
          </Button>
        </div>
      </div>
      {step.target && <TextField label="Where it is, in words" value={step.where ?? ''} maxLength={200} help="Such as “the New igloo button, top right”." onChange={(e) => onChange({ where: e.target.value })} error={bad('where')} />}
      <Code label="Shown when" help="Optional. A CEL expression; the step is skipped for people it is false for." value={step.when ?? ''} onChange={(when) => onChange({ when })} />
      {!step.quiz && (
        <div className="field">
          <Select label="Done when" value={event} onChange={(e) => onChange({ complete_when: e.target.value ? { ...Object.fromEntries(values), event: e.target.value } : undefined })}>
            <option value="">The person presses Next</option>
            {events.map((ev) => (
              <option key={ev} value={ev}>
                {ev}
              </option>
            ))}
          </Select>
          {event && (
            <ValuePairs
              pairs={values}
              onChange={setValues}
              label={`Values ${event} must carry`}
            />
          )}
        </div>
      )}
      <Quiz step={step} n={n} error={bad('quiz')} onChange={onChange} />
      </div>
    </li>
  )
}

/** A step's picture: uploaded (PNG, JPEG, GIF or WebP, at most 2 MB), with words for it. */
function StepImage({ step, n, error, onChange }: { step: DocumentStep; n: number; error?: string; onChange: (patch: Partial<DocumentStep>) => void }) {
  const [state, setState] = useState<{ busy?: boolean; error?: string }>({})
  const inputId = useId()
  const upload = (file: File | undefined) => {
    if (!file) return
    if (file.size > 2 * 1024 * 1024) return setState({ error: 'An image can be at most 2 MB.' })
    setState({ busy: true })
    sendFile<{ id: string }>('/api/admin/tutorial-images', file, 'application/octet-stream').then(
      (img) => {
        setState({})
        onChange({ image: img.id })
      },
      (e: unknown) => setState({ error: e instanceof ApiError ? e.message : 'The image could not be uploaded.' }),
    )
  }
  return (
    <div className="field tutorial-editor__image" data-tour={`tutorial-image-${n}`}>
      {step.image ? (
        <>
          <img src={imageURL(step.image)} alt="" className="tutorial-editor__thumb" />
          <TextField label="What the image shows" value={step.image_alt ?? ''} maxLength={300} help="Read out to people who cannot see it." onChange={(e) => onChange({ image_alt: e.target.value })} error={error} />
          <Button variant="ghost" icon="close" onClick={() => onChange({ image: undefined, image_alt: undefined })}>
            Remove image
          </Button>
        </>
      ) : (
        <>
          <label htmlFor={inputId} className="field__label">
            Image
          </label>
          <input id={inputId} type="file" accept="image/png,image/jpeg,image/gif,image/webp" disabled={state.busy} aria-describedby={`${inputId}-help`} onChange={(e) => upload(e.target.files?.[0])} />
          <p id={`${inputId}-help`} className="field__help">
            {state.busy ? 'Uploading…' : 'Optional. PNG, JPEG, GIF or WebP, at most 2 MB.'}
          </p>
        </>
      )}
      {state.error && (
        <p className="field__error" role="alert">
          {state.error}
        </p>
      )}
    </div>
  )
}

function ValuePairs({ pairs, onChange, label }: { pairs: [string, string][]; onChange: (p: [string, string][]) => void; label: string }) {
  return (
    <fieldset className="tutorial-editor__choices">
      <legend>{label}</legend>
      {pairs.map(([k, v], i) => (
        <div key={i} className="tutorial-editor__pair">
          <TextField label="Name" value={k} spellCheck={false} onChange={(e) => onChange(pairs.map((p, n) => (n === i ? [e.target.value, p[1]] : p)))} />
          <TextField label="Value" value={v} spellCheck={false} onChange={(e) => onChange(pairs.map((p, n) => (n === i ? [p[0], e.target.value] : p)))} />
        </div>
      ))}
      <Button variant="ghost" icon="plus" onClick={() => onChange([...pairs, ['', '']])}>
        Add a value
      </Button>
    </fieldset>
  )
}

function Quiz({ step, n, error, onChange }: { step: DocumentStep; n: number; error?: string; onChange: (patch: Partial<DocumentStep>) => void }) {
  const q = step.quiz
  if (!q)
    return (
      <Button variant="ghost" icon="plus" onClick={() => onChange({ quiz: { question: '', options: ['', ''], answer: 0 }, complete_when: undefined })} data-tour={`tutorial-quiz-${n}`}>
        Make it a quiz question
      </Button>
    )
  const set = (patch: Partial<typeof q>) => onChange({ quiz: { ...q, ...patch } })
  return (
    <fieldset className="tutorial-editor__choices" data-tour={`tutorial-quiz-${n}`}>
      <legend>Quiz question</legend>
      <TextField label="Question" value={q.question} maxLength={500} onChange={(e) => set({ question: e.target.value })} />
      {q.options.map((o, i) => (
        <div key={i} className="tutorial-editor__option">
          <input type="radio" name={`answer-${n}`} checked={q.answer === i} aria-label={`Answer ${i + 1} is right`} onChange={() => set({ answer: i })} />
          <TextField label={`Answer ${i + 1}`} value={o} maxLength={300} onChange={(e) => set({ options: q.options.map((x, k) => (k === i ? e.target.value : x)) })} />
          <Button
            variant="ghost"
            icon="close"
            aria-label={`Remove answer ${i + 1}`}
            disabled={q.options.length <= 2}
            onClick={() => set({ options: q.options.filter((_, k) => k !== i), answer: q.answer === i ? 0 : q.answer > i ? q.answer - 1 : q.answer })}
          />
        </div>
      ))}
      {error && <p className="field__error">{error}</p>}
      <span className="page__actions">
        <Button variant="ghost" icon="plus" disabled={q.options.length >= 8} onClick={() => set({ options: [...q.options, ''] })}>
          Add an answer
        </Button>
        <Button variant="ghost" onClick={() => onChange({ quiz: undefined })}>
          Not a quiz
        </Button>
      </span>
    </fieldset>
  )
}

/** The tutorial as people will see it, step by step, and for which personas it is recommended. */
function Preview({ doc, step = 0 }: { doc: TutorialDocument; step?: number }) {
  const [persona, setPersona] = useState('developer')
  const [at, setAt] = useState(step)
  useEffect(() => setAt(step), [step])
  const [user, setUser] = useState('')
  // What the server showed, kept only while the draft it was made from stands.
  const [seen, setSeen] = useState<{ doc: TutorialDocument; offered: boolean; steps: DocumentStep[] }>()
  const [asking, setAsking] = useState(false)
  const [failure, setFailure] = useState('')
  const real = seen?.doc === doc ? seen : undefined
  const steps = real ? real.steps : doc.steps
  const place = Math.max(0, Math.min(at, steps.length - 1))
  const s = steps[place]
  const show = () => {
    setAsking(true)
    setFailure('')
    sendJSON<{ offered: boolean; steps: DocumentStep[] }>('POST', `${path}/preview`, { document: cleaned(doc), user: user || undefined }).then(
      (r) => {
        setAsking(false)
        setAt(0)
        setSeen({ doc, ...r })
      },
      (e: unknown) => {
        setAsking(false)
        setFailure((e instanceof ApiError && e.detail) || 'Unable to show the preview. Check your connection and try again.')
      },
    )
  }
  return (
    <aside className="tutorial-editor__preview" aria-label="Preview" data-tour="tutorial-preview">
      <h2>Preview</h2>
      <Select label="As" value={persona} onChange={(e) => setPersona(e.target.value)}>
        {previewPersonas.map(([id, words]) => (
          <option key={id} value={id}>
            {words}
          </option>
        ))}
      </Select>
      <PersonPicker label="With the access of" none="Yourself" value={user} onChange={(id) => (setUser(id), setSeen(undefined))} />
      <Button loading={asking} onClick={show}>
        Show what they would see
      </Button>
      {failure && (
        <p className="notice notice--error" role="alert">
          {failure}
        </p>
      )}
      {real && (
        <p className="rows__meta" role="status">
          {real.offered ? 'Offered to them.' : 'Not offered to them: its rule does not hold.'} Showing {real.steps.length} of {doc.steps.length} steps.
        </p>
      )}
      <p className="rows__meta">
        {forPersona(doc, persona) ? (
          <StatusBadge tone="done">Recommended to them</StatusBadge>
        ) : (
          <span>Not in their recommendations: written for {doc.audience.map((a) => audienceWords[a] ?? a).join(', ') || 'nobody yet'}</span>
        )}
        {doc.requires && <span>Only where “{doc.requires}” holds</span>}
      </p>
      {s && (
        <div className="tutorial-editor__card">
          <p className="rows__meta">
            Step {place + 1} of {steps.length} · {doc.duration_min} min
          </p>
          <h3>{s.title || 'Untitled step'}</h3>
          {s.body && <Markdown className="tutorial__body" md={s.body} />}
          {s.image && <img className="tutorial__image" src={imageURL(s.image)} alt={s.image_alt ?? ''} />}
          {s.video && <StepVideo src={s.video} caption={s.video_caption} />}
          {s.target && <p className="tutorial__where">{s.where || `Points at ${s.target}`}</p>}
          {s.quiz && (
            <fieldset className="tutorial-editor__choices">
              <legend>{s.quiz.question || 'Question'}</legend>
              {s.quiz.options.map((o, i) => (
                <label key={i} className="tutorial-editor__answer">
                  <input type="radio" name="preview-answer" disabled /> {o || `Answer ${i + 1}`}
                  {i === s.quiz!.answer && <span className="visually-hidden"> (right)</span>}
                </label>
              ))}
            </fieldset>
          )}
          {s.complete_when?.event && <p className="rows__meta">Moves on when {s.complete_when.event} happens.</p>}
          {s.when && <p className="rows__meta">Only for people where “{s.when}” holds.</p>}
          <span className="page__actions">
            <Button disabled={place === 0} onClick={() => setAt(place - 1)}>
              Back
            </Button>
            <Button disabled={place >= steps.length - 1} onClick={() => setAt(place + 1)}>
              Next
            </Button>
          </span>
        </div>
      )}
    </aside>
  )
}
