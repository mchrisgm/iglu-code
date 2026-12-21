import { useEffect, useState } from 'react'
import { watchForUpdates } from '../pwa'
import { Button } from './Button'

/** "New version available" once a release is deployed (spec §29.4); reloading applies it. */
export function UpdateToast() {
  const [apply, setApply] = useState<() => void>()
  const [dismissed, setDismissed] = useState(false)
  useEffect(() => watchForUpdates((a) => setApply(() => a)), [])
  return (
    <div className="update-toast" role="status" data-tour="update-toast" hidden={!apply || dismissed}>
      {apply && !dismissed && (
        <>
          <span>A new version of Iglu is available.</span>
          <Button variant="primary" onClick={apply}>
            Reload
          </Button>
          <Button variant="ghost" onClick={() => setDismissed(true)}>
            Later
          </Button>
        </>
      )}
    </div>
  )
}
