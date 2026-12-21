import { Logo } from '../components'
import './hosting.css'

/**
 * Where /sites/open sends a viewer for a site that does not exist or is not
 * shared with them (spec §24.6): the same page either way, so it says nothing
 * about which sites exist.
 */
export function SiteNotFound() {
  return (
    <main className="site-missing" data-tour="site-not-found">
      <div>
        <Logo title="Iglu" />
        <h1>This site isn’t available</h1>
        <p>It may not exist, it may have ended, or it isn’t shared with you. Ask the person who sent you the link to share it with you.</p>
        <a href="/">Go to Iglu</a>
      </div>
    </main>
  )
}
