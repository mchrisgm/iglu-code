import { useId, type SelectHTMLAttributes } from 'react'
import { Icon } from './Icon'

type Props = SelectHTMLAttributes<HTMLSelectElement> & {
  label: string
  help?: string
  /** What is wrong and how to fix it. Replaces the help text. */
  error?: string
}

/** A labelled choice of one from a list, with help and error text wired up as TextField does. */
export function Select({ label, help, error, className = '', children, ...rest }: Props) {
  const id = useId()
  const noteId = `${id}-note`
  return (
    <div className={`field ${className}`}>
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <select id={id} className="field__input" aria-invalid={error ? true : undefined} aria-describedby={error || help ? noteId : undefined} {...rest}>
        {children}
      </select>
      {error ? (
        <p id={noteId} className="field__error">
          <Icon name="alert" />
          {error}
        </p>
      ) : (
        help && (
          <p id={noteId} className="field__help">
            {help}
          </p>
        )
      )}
    </div>
  )
}
