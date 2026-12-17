import { ButtonLink, EmptyState } from '../components'
import './shell.css'

export function NotFound() {
  return (
    <main className="page">
      <h1>Page not found</h1>
      <EmptyState title="There’s nothing at this address" action={<ButtonLink href="/">Go to the dashboard</ButtonLink>}>
        The link may be old, or the page may have moved.
      </EmptyState>
    </main>
  )
}
