import { Button } from '../components'
import type { GateTutorial } from './iglooDataView'
import { useTutorialPlayer } from './TutorialPlayer'

/** "Complete … to unlock", with Start, for each tutorial still to pass (spec §29.3). */
export function Locked({ tutorials }: { tutorials: GateTutorial[] }) {
  const { start } = useTutorialPlayer()
  return tutorials.map((g) => (
    <p key={g.id} className="data-unmet" data-tour={`data-locked-${g.id}`}>
      Complete {g.title} to unlock.{' '}
      <Button variant="ghost" onClick={() => start(g.id)} aria-label={`Start ${g.title}`}>
        Start
      </Button>
    </p>
  ))
}
