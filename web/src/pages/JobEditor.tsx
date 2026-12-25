import { useEffect, useId, useRef, useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { operations } from '../api/schema'
import { Button, Checkbox, Dialog, Icon, Select, Skeleton, TextField } from '../components'
import { words } from './hostingView'
import { afterRuns, clockIn, cronOf, draftOf, formOf, presets, weekdays, type Every, type Form, type Job, type JobLimits, type Param, type ParamKind } from './jobsView'
import { useLoad } from './useLoad'

type Folder = operations['listIglooNotebooks']['responses'][200]['content']['application/json']
type Preview = operations['previewJobSchedule']['responses'][200]['content']['application/json']

const removed = <T,>(list: T[], i: number) => list.filter((_, at) => at !== i)
const replaced = <T,>(list: T[], i: number, v: T) => list.map((x, at) => (at === i ? v : x))

/** Fields a refusal's code points at, so its message shows by the field. */
const fieldOf: Record<string, string> = { name: 'name', command: 'command', notebook: 'notebook', params: 'params', schedule: 'schedule', max_schedules: 'schedule', timeout: 'timeout', outputs: 'outputs' }

/** The job editor (spec §23.4): a new job in an igloo, from start where one is suggested, or a change to job. */
export function JobEditor({ iglooId, running, limits, job, start, onClose, onSaved }: { iglooId: string; running: boolean; limits: JobLimits; job?: Job; start?: Partial<Form>; onClose: () => void; onSaved: (j: Job) => void }) {
  const [f, setF] = useState(() => formOf(limits, job, start))
  const [failure, setFailure] = useState<ApiError>()
  const [saving, setSaving] = useState(false)
  const form = useRef<HTMLDivElement>(null)
  const set = (patch: Partial<Form>) => setF((old) => ({ ...old, ...patch }))
  const errorAt = (field: string) => (failure && fieldOf[failure.code] === field ? failure.detail : undefined)
  // The refused field may be scrolled out of sight in a long form.
  useEffect(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(), [failure])

  const save = async () => {
    setSaving(true)
    setFailure(undefined)
    try {
      onSaved(await sendJSON<Job>(job ? 'PATCH' : 'POST', job ? `/api/jobs/${job.id}` : `/api/igloos/${iglooId}/jobs`, draftOf(f)))
    } catch (e) {
      setFailure(e instanceof ApiError ? e : new ApiError(0))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog
      open
      size="large"
      onClose={onClose}
      title={job ? `Edit ${job.name}` : 'New job'}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="job-save">
            {job ? 'Save changes' : 'Create job'}
          </Button>
        </>
      }
    >
      <div className="job-form" ref={form} data-tour="job-editor">
        {failure && !fieldOf[failure.code] && (
          <p className="notice notice--error job-form__wide" role="alert">
            {failure.detail || 'Unable to save the job. Check your connection and try again.'}
          </p>
        )}
        <section aria-labelledby="job-what" className="job-form__section">
          <h3 id="job-what">What it runs</h3>
          <TextField label="Name" value={f.name} maxLength={80} autoComplete="off" onChange={(e) => set({ name: e.target.value })} error={errorAt('name')} data-tour="job-name" />
          <div className="segmented job-form__kind" role="group" aria-label="What to run">
            <button type="button" aria-pressed={f.kind === 'command'} onClick={() => set({ kind: 'command' })}>
              A command
            </button>
            <button type="button" aria-pressed={f.kind === 'notebook'} onClick={() => set({ kind: 'notebook' })}>
              A notebook
            </button>
          </div>
          {f.kind === 'command' ? (
            <CommandBuilder program={f.program} args={f.args} onChange={set} error={errorAt('command')} />
          ) : (
            <NotebookFields iglooId={iglooId} running={running} form={f} onChange={set} error={errorAt('notebook')} paramsError={errorAt('params')} />
          )}
          <TextField
            label="Working folder (optional)"
            value={f.workdir}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => set({ workdir: e.target.value })}
            help={f.kind === 'notebook' ? 'The notebook’s own folder when empty.' : 'Inside the work folder, such as reports/q3. When empty, the work folder itself.'}
          />
          <Lines
            label="Environment variables (optional)"
            value={f.env}
            onChange={(env) => set({ env })}
            help="One NAME=value on each line. Don’t put secrets here: the igloo’s own secrets are there already."
            error={f.kind === 'notebook' ? errorAt('command') : undefined}
          />
          <Lines
            label="Files to list after a run (optional)"
            value={f.outputs}
            onChange={(outputs) => set({ outputs })}
            help="One pattern on each line, inside the working folder, such as out/*.csv. Files a run made or changed are listed with their sizes."
            error={errorAt('outputs')}
          />
        </section>
        <div className="job-form__side">
          <section aria-labelledby="job-when" className="job-form__section">
            <h3 id="job-when">When it runs</h3>
            <ScheduleFields form={f} limits={limits} onChange={set} error={errorAt('schedule')} />
          </section>
          <section aria-labelledby="job-then" className="job-form__section">
            <h3 id="job-then">Limits and notices</h3>
            <TextField
              label="Stop it after (minutes)"
              type="number"
              inputMode="numeric"
              min={1}
              max={limits.max_hours * 60}
              value={f.timeout}
              onChange={(e) => set({ timeout: e.target.value })}
              error={errorAt('timeout')}
              help={`${limits.max_hours * 60} minutes at most.`}
            />
            <Select label="If its last run is still going" value={f.concurrency} onChange={(e) => set({ concurrency: e.target.value })}>
              <option value="skip">Skip the new run</option>
              <option value="queue">Run it when the last one ends</option>
            </Select>
            <Select
              label="When the igloo’s last job ends"
              value={f.afterRun}
              onChange={(e) => set({ afterRun: e.target.value })}
              help={f.afterRun === 'return_to_previous' ? 'An igloo that was saved is started for the job, then saved again.' : undefined}
            >
              {Object.entries(afterRuns).map(([value, text]) => (
                <option key={value} value={value}>
                  {text}
                </option>
              ))}
            </Select>
            <fieldset className="job-form__options">
              <legend>Notify me</legend>
              <Checkbox label="When a run fails" checked={f.onFailure} onChange={(e) => set({ onFailure: e.target.checked })} />
              <Checkbox label="When a run succeeds" checked={f.onSuccess} onChange={(e) => set({ onSuccess: e.target.checked })} />
            </fieldset>
          </section>
        </div>
      </div>
    </Dialog>
  )
}

/** A program and its arguments, each in a field of its own: nothing here is a shell line (spec §23.4). */
function CommandBuilder({ program, args, onChange, error }: { program: string; args: string[]; onChange: (p: Partial<Form>) => void; error?: string }) {
  const list = useRef<HTMLOListElement>(null)
  const [focus, setFocus] = useState<number>()
  useEffect(() => {
    if (focus !== undefined) list.current?.querySelectorAll('input')[focus]?.focus()
    setFocus(undefined)
  }, [focus])
  const add = (at: number) => {
    onChange({ args: [...args.slice(0, at), '', ...args.slice(at)] })
    setFocus(at)
  }
  const typed = words(program)
  return (
    <div className="job-form__group" data-tour="job-command">
      <TextField
        label="Program"
        placeholder="python"
        value={program}
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => onChange({ program: e.target.value })}
        error={error}
        help="Only the program. Each argument goes in a field of its own, and reaches it exactly as typed."
      />
      {typed.length > 1 && (
        <p className="job-form__hint">
          This looks like a whole command.
          <Button variant="ghost" onClick={() => onChange({ program: typed[0], args: [...typed.slice(1), ...args] })}>
            Split it into arguments
          </Button>
        </p>
      )}
      {args.length > 0 && (
        <ol className="job-form__list" aria-label="Arguments" ref={list}>
          {args.map((a, i) => (
            <li key={i}>
              <input
                className="field__input"
                aria-label={`Argument ${i + 1}`}
                value={a}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => onChange({ args: replaced(args, i, e.target.value) })}
                onKeyDown={(e) => {
                  if (e.key !== 'Enter') return
                  e.preventDefault()
                  add(i + 1)
                }}
              />
              <Button variant="ghost" icon="close" aria-label={`Remove argument ${i + 1}`} onClick={() => onChange({ args: removed(args, i) })} />
            </li>
          ))}
        </ol>
      )}
      <Button icon="plus" onClick={() => add(args.length)} className="job-form__add">
        Add argument
      </Button>
    </div>
  )
}

const kinds: Record<ParamKind, string> = { text: 'Text', number: 'Number', boolean: 'True or false' }

/** The notebook, picked from the running igloo's work folder or typed, and its parameters (spec §23.4). */
function NotebookFields({ iglooId, running, form: f, onChange, error, paramsError }: { iglooId: string; running: boolean; form: Form; onChange: (p: Partial<Form>) => void; error?: string; paramsError?: string }) {
  const [picking, setPicking] = useState(false)
  const param = (i: number, patch: Partial<Param>) => onChange({ params: replaced(f.params, i, { ...f.params[i], ...patch }) })
  return (
    <div className="job-form__group" data-tour="job-notebook">
      <div className="job-form__pick">
        <TextField
          label="Notebook"
          placeholder="notebooks/analysis.ipynb"
          value={f.notebook}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => onChange({ notebook: e.target.value })}
          error={error}
          help={running ? 'Each run keeps its own copy with the results; the notebook itself is not changed.' : 'Start the igloo to pick it from the work folder, or type its path in there.'}
        />
        {running && (
          <Button aria-expanded={picking} onClick={() => setPicking(!picking)}>
            {picking ? 'Close the list' : 'Pick a notebook'}
          </Button>
        )}
      </div>
      {picking && (
        <NotebookPicker
          iglooId={iglooId}
          onPick={(notebook) => {
            onChange({ notebook })
            setPicking(false)
          }}
        />
      )}
      <fieldset className="job-form__options">
        <legend>Parameters</legend>
        <p className="field__help">They replace the values in the notebook’s cell tagged “parameters”.</p>
        {f.params.map((p, i) => (
          <div className="job-form__param" key={i}>
            <TextField label="Name" value={p.name} autoComplete="off" spellCheck={false} onChange={(e) => param(i, { name: e.target.value })} />
            <Select label="Kind" value={p.kind} onChange={(e) => param(i, { kind: e.target.value as ParamKind, value: e.target.value === 'boolean' ? 'true' : p.kind === 'boolean' ? '' : p.value })}>
              {Object.entries(kinds).map(([k, text]) => (
                <option key={k} value={k}>
                  {text}
                </option>
              ))}
            </Select>
            {p.kind === 'boolean' ? (
              <Select label="Value" value={p.value} onChange={(e) => param(i, { value: e.target.value })}>
                <option value="true">True</option>
                <option value="false">False</option>
              </Select>
            ) : (
              <TextField label="Value" inputMode={p.kind === 'number' ? 'decimal' : undefined} value={p.value} autoComplete="off" onChange={(e) => param(i, { value: e.target.value })} />
            )}
            <Button variant="ghost" icon="close" aria-label={`Remove parameter ${p.name || i + 1}`} onClick={() => onChange({ params: removed(f.params, i) })} />
          </div>
        ))}
        {paramsError && (
          <p className="field__error" role="alert">
            <Icon name="alert" />
            {paramsError}
          </p>
        )}
        <Button icon="plus" className="job-form__add" onClick={() => onChange({ params: [...f.params, { name: '', kind: 'text', value: '' }] })}>
          Add parameter
        </Button>
      </fieldset>
    </div>
  )
}

function NotebookPicker({ iglooId, onPick }: { iglooId: string; onPick: (path: string) => void }) {
  const [folder, setFolder] = useState('.')
  const parts = folder === '.' ? [] : folder.split('/')
  return (
    <div className="job-form__picker" data-tour="job-notebook-picker">
      <nav aria-label="Folder" className="downloads__crumbs">
        <Button variant="ghost" onClick={() => setFolder('.')} aria-current={parts.length === 0 ? 'location' : undefined}>
          work
        </Button>
        {parts.map((p, i) => (
          <Button key={i} variant="ghost" onClick={() => setFolder(parts.slice(0, i + 1).join('/'))} aria-current={i === parts.length - 1 ? 'location' : undefined}>
            {p}
          </Button>
        ))}
      </nav>
      <Listing key={folder} iglooId={iglooId} folder={folder} onOpen={setFolder} onPick={onPick} />
    </div>
  )
}

function Listing({ iglooId, folder, onOpen, onPick }: { iglooId: string; folder: string; onOpen: (f: string) => void; onPick: (path: string) => void }) {
  const loaded = useLoad(() => getJSON<Folder>(`/api/igloos/${iglooId}/notebooks?path=${encodeURIComponent(folder)}`))
  if (loaded.status === 'loading') return <Skeleton label="Looking in the folder" lines={3} />
  if (loaded.status === 'error') {
    return (
      <p className="notice notice--error" role="alert">
        {loaded.error.detail || 'Unable to look in the folder.'} <Button onClick={loaded.retry}>Try again</Button>
      </p>
    )
  }
  const { entries, truncated } = loaded.data
  const at = (name: string) => (folder === '.' ? name : `${folder}/${name}`)
  return (
    <>
      {entries.length === 0 ? (
        <p className="field__help">No notebooks or folders here.</p>
      ) : (
        <ul aria-label="Notebooks and folders">
          {entries.map((e) => (
            <li key={e.name}>
              <Button variant="ghost" icon={e.folder ? 'chevron' : 'open'} onClick={() => (e.folder ? onOpen(at(e.name)) : onPick(at(e.name)))}>
                {e.name}
                {e.folder && <span className="visually-hidden"> (folder)</span>}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {truncated && <p className="field__help">The folder holds more than is shown. Type the path instead.</p>}
    </>
  )
}

const zones = Intl.supportedValuesOf('timeZone')

/** The cron helper (spec §23.4): presets in words, raw cron, and the next five runs. */
function ScheduleFields({ form: f, limits, onChange, error }: { form: Form; limits: JobLimits; onChange: (p: Partial<Form>) => void; error?: string }) {
  const zonesId = useId()
  const t = f.timing
  const timing = (patch: Partial<Form['timing']>) => onChange({ timing: { ...t, ...patch } })
  const may = limits.jobs === 'scheduled'
  return (
    <div className="job-form__group" data-tour="job-schedule">
      <Checkbox
        label="Run it on a schedule"
        checked={f.scheduled}
        disabled={!may && !f.scheduled}
        onChange={(e) => onChange({ scheduled: e.target.checked })}
        note={may ? `You have ${limits.schedules} of the ${limits.max_schedules} schedules your policies allow.` : 'Your policies let you run jobs yourself, but not on a schedule.'}
      />
      {f.scheduled && (
        <>
          <div className="job-form__when">
            <Select label="Repeats" value={t.every} onChange={(e) => timing({ every: e.target.value as Every, cron: cronOf(t) })} error={error}>
              {presets.map(([value, text]) => (
                <option key={value} value={value}>
                  {text}
                </option>
              ))}
            </Select>
            {t.every === 'weekly' && (
              <Select label="On" value={t.weekday} onChange={(e) => timing({ weekday: e.target.value })}>
                {weekdays.map((d, i) => (
                  <option key={d} value={i}>
                    {d}
                  </option>
                ))}
              </Select>
            )}
            {t.every === 'monthly' && <TextField label="Day of the month" type="number" min={1} max={31} value={t.monthday} onChange={(e) => timing({ monthday: e.target.value })} />}
            {t.every === 'hourly' && <TextField label="Minutes past" type="number" min={0} max={59} value={t.minute} onChange={(e) => timing({ minute: e.target.value })} />}
            {!['hourly', 'custom'].includes(t.every) && <TextField label="At" type="time" value={t.time} onChange={(e) => timing({ time: e.target.value })} />}
          </div>
          {t.every === 'custom' && (
            <TextField label="Cron" value={t.cron} autoComplete="off" spellCheck={false} onChange={(e) => timing({ cron: e.target.value })} help="Minute, hour, day of the month, month and day of the week, such as 0 7 * * 1-5." />
          )}
          <TextField label="Time zone" list={zonesId} value={f.tz} autoComplete="off" spellCheck={false} onChange={(e) => onChange({ tz: e.target.value })} />
          <datalist id={zonesId}>
            {zones.map((z) => (
              <option key={z} value={z} />
            ))}
          </datalist>
          <div className="job-form__when">
            <TextField label="First day (optional)" type="date" value={f.starts} max={f.ends || undefined} onChange={(e) => onChange({ starts: e.target.value })} />
            <TextField label="Last day (optional)" type="date" value={f.ends} min={f.starts || undefined} onChange={(e) => onChange({ ends: e.target.value })} />
          </div>
          <NextRuns cron={cronOf(t)} tz={f.tz.trim()} starts={f.starts} ends={f.ends} />
        </>
      )}
    </div>
  )
}

/** The schedule's next five times, asked for a moment after typing stops. */
function NextRuns({ cron, tz, starts, ends }: { cron: string; tz: string; starts: string; ends: string }) {
  const [preview, setPreview] = useState<Preview & { tz: string }>()
  useEffect(() => {
    let current = true
    const q = new URLSearchParams({ cron, tz, ...(starts && { starts_on: starts }), ...(ends && { ends_on: ends }) })
    const timer = setTimeout(() => {
      getJSON<Preview>(`/api/jobs/schedule-preview?${q}`).then(
        (got) => current && setPreview({ ...got, tz }),
        () => current && setPreview(undefined), // the save says what is wrong
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [cron, tz, starts, ends])
  return (
    <div className="job-form__next" aria-live="polite" data-tour="job-next-runs">
      <h4>Next runs</h4>
      {!preview ? (
        <p>…</p>
      ) : preview.problem ? (
        <p>{preview.problem}</p>
      ) : preview.times.length === 0 ? (
        <p>None: this schedule never comes round again.</p>
      ) : (
        <ol>
          {preview.times.map((at) => (
            <li key={at}>
              <time dateTime={at}>{clockIn(preview.tz, at)}</time>
            </li>
          ))}
        </ol>
      )}
    </div>
  )
}

/** A field of several lines. */
function Lines({ label, value, onChange, help, error }: { label: string; value: string; onChange: (v: string) => void; help: string; error?: string }) {
  const id = useId()
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <textarea id={id} className="field__input field__input--area" rows={2} spellCheck={false} value={value} aria-invalid={error ? true : undefined} aria-describedby={`${id}-note`} onChange={(e) => onChange(e.target.value)} />
      {error ? (
        <p id={`${id}-note`} className="field__error">
          <Icon name="alert" />
          {error}
        </p>
      ) : (
        <p id={`${id}-note`} className="field__help">
          {help}
        </p>
      )}
    </div>
  )
}
