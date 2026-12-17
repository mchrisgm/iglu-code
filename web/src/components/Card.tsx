import type { HTMLAttributes, ReactNode } from 'react'

type Props = Omit<HTMLAttributes<HTMLElement>, 'title'> & {
  title?: ReactNode
  /** Shown opposite the title: a badge or a button. */
  aside?: ReactNode
}

/** A bordered surface for one object. Do not nest cards. */
export function Card({ title, aside, className = '', children, ...rest }: Props) {
  return (
    <article className={`card ${className}`} {...rest}>
      {(title || aside) && (
        <header className="card__header">
          {title && <h3>{title}</h3>}
          {aside}
        </header>
      )}
      {children}
    </article>
  )
}
