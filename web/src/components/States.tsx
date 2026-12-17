import type { ReactNode } from 'react'
import { Button } from './Button'
import { Icon } from './Icon'

/** A loading placeholder. `label` is announced to screen readers. */
export function Skeleton({ label, lines = 3 }: { label: string; lines?: number }) {
  return (
    <div className="skeleton" role="status">
      <span className="visually-hidden">{label}</span>
      {Array.from({ length: lines }, (_, i) => (
        <div key={i} className="skeleton__line" aria-hidden="true" />
      ))}
    </div>
  )
}

/** Shown when there is nothing yet. Say what the next step is and offer it. */
export function EmptyState({ title, children, action }: { title: string; children: ReactNode; action?: ReactNode }) {
  return (
    <div className="state">
      <Icon name="inbox" />
      <h3>{title}</h3>
      <p>{children}</p>
      {action && <div className="state__action">{action}</div>}
    </div>
  )
}

/** Shown when loading failed. Name the problem; `onRetry` adds a retry button. */
export function ErrorState({ title, children, onRetry }: { title: string; children: ReactNode; onRetry?: () => void }) {
  return (
    <div className="state state--error" role="alert">
      <Icon name="alert" />
      <h3>{title}</h3>
      <p>{children}</p>
      {onRetry && (
        <div className="state__action">
          <Button icon="retry" onClick={onRetry}>
            Try again
          </Button>
        </div>
      )}
    </div>
  )
}
