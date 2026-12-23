import { Checkbox, Select, Time } from '../components'
import { dateFormat } from '../time'
import { sourcesOf, stopFor, type DuplicateChoices } from './duplicateView'
import type { IglooStatus } from './iglooView'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

type Props = {
  igloo: { name: string; status: IglooStatus }
  choices: DuplicateChoices
  /** A save point's name; empty for the igloo as it is now. */
  source: string
  onSource: (v: string) => void
  stop: boolean
  onStop: (v: boolean) => void
  jobs: boolean
  onJobs: (v: boolean) => void
  /** Which settings the policies changed, in words. */
  adjusted?: string
}

/** What a duplicate is copied from, how, and whether its jobs come along (spec §25.1). */
export function CopyFrom({ igloo, choices, source, onSource, stop, onStop, jobs, onJobs, adjusted }: Props) {
  const stops = stopFor(choices, igloo.status, source)
  return (
    <div className="new-igloo__group" data-tour="duplicate-source">
      <p className="page__hint">
        The copy gets all files of {igloo.name}, the home folder included. It gets secrets of its own, and no shares or hosted sites.
      </p>
      <Select label="Copy" value={source} onChange={(e) => onSource(e.target.value)}>
        {sourcesOf(choices).map((s) => (
          <option key={s.value} value={s.value} disabled={!s.usable}>
            {s.label}
          </option>
        ))}
      </Select>
      {stops !== 'no' && (
        <Checkbox
          label={`Stop ${igloo.name} while it is copied`}
          note={
            stops === 'must'
              ? 'Its network drives are connected, so it has to stop. It starts again when the copy is made.'
              : 'It starts again when the copy is made. Without this, the copy is as after a power cut: files saved a moment before are there, and a database or build that was busy may need to repair itself.'
          }
          checked={stops === 'must' || stop}
          disabled={stops === 'must'}
          onChange={(e) => onStop(e.target.checked)}
          data-tour="duplicate-stop"
        />
      )}
      {stops === 'ask' && !stop && <p className="page__hint">{igloo.name} shows as saving meanwhile. Programs in it go on, but pages that open its workspace wait until the copy is made.</p>}
      {choices.jobs > 0 && (
        <Checkbox
          label={choices.jobs === 1 ? 'Copy its job' : `Copy its ${choices.jobs} jobs`}
          note="They are turned off in the copy until you turn them on."
          checked={jobs}
          onChange={(e) => onJobs(e.target.checked)}
          data-tour="duplicate-jobs"
        />
      )}
      {adjusted && (
        <p className="notice" data-tour="duplicate-adjusted">
          {adjusted}
        </p>
      )}
      {choices.approved_until && (
        <p className="page__hint">
          Your approval is good for one copy and ends <Time at={choices.approved_until}>{when(new Date(choices.approved_until))}</Time>.
        </p>
      )}
    </div>
  )
}
