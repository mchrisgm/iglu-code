import type { components } from '../api/schema'
import { busy, type IglooStatus } from './iglooView'

export type IglooPR = components['schemas']['IglooPullRequest']
export type Pull = components['schemas']['PullRequest']

/** A pull request picked on the Repos page to open in an igloo (spec §11.2). */
export type PickedPR = Pick<IglooPR, 'provider' | 'repo'> & Pick<Pull, 'number' | 'title' | 'url' | 'source_branch' | 'fork'>

/** Whether "Update to latest" has newer commits to bring in. */
export const behind = (pr: IglooPR, status: IglooStatus) => status === 'running' && pr.state === 'open' && pr.head_sha !== '' && pr.head_sha !== pr.latest_sha

const hour = 3_600_000

/** What becomes of an igloo whose pull request is no longer open; empty while it is. */
export function closedText(pr: IglooPR, status: IglooStatus, now: Date): string {
  if (pr.state === 'open') return ''
  const was = `Pull request #${pr.number} was ${pr.state}.`
  if (!pr.deletes_at) return was
  if (pr.unpushed === 'some') return `${was} This igloo holds work that is not pushed, so Iglu won’t delete it. Keep it, or delete it yourself.`
  if (pr.unpushed === 'unknown' && status !== 'running' && !busy(status)) return `${was} Iglu can’t tell whether all work in this igloo is pushed, so it won’t delete it. Keep it, or delete it yourself.`
  const left = new Date(pr.deletes_at).getTime() - now.getTime()
  const hours = Math.max(1, Math.round(left / hour))
  const goes = left <= 0 ? 'Iglu is about to delete this igloo' : `Iglu deletes this igloo in ${hours} ${hours === 1 ? 'hour' : 'hours'}`
  return `${was} ${goes}, unless you keep it${pr.unpushed === 'unknown' ? ' or it holds work that is not pushed' : ''}.`
}

/** What a pull request's igloo is named after. */
export const prName = ({ number, repo }: Pick<PickedPR, 'number' | 'repo'>) => `pr-${number}-${repo.split('/').pop()}`

/** Where the branch of a pull request from another repository is. */
export const forkNote = (fork: string | undefined, may: boolean) => (!fork ? '' : may ? `From ${fork}` : `From ${fork}. Pull requests from other repositories can’t be opened in igloos here.`)
