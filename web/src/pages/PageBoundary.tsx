import { Component, type ReactNode } from 'react'
import { ErrorState } from '../components'

/**
 * Keeps a page that cannot load, or that throws while drawing, from taking the
 * whole app down with it. Pages load when first opened, so a tab left open
 * across a release asks for a script the server no longer has. `at` is the
 * address: moving to another page clears the failure. React remembers a failed
 * load for good, so trying again means reloading the tab.
 */
export class PageBoundary extends Component<{ at: string; children: ReactNode }, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  componentDidUpdate(before: { at: string }) {
    if (this.state.failed && before.at !== this.props.at) this.setState({ failed: false })
  }

  render() {
    if (!this.state.failed) return this.props.children
    return (
      <main className="page">
        <ErrorState title="This page didn’t load" onRetry={() => window.location.reload()}>
          Iglu may have been updated since you opened this tab, or the connection dropped. Try again to reload it.
        </ErrorState>
      </main>
    )
  }
}
