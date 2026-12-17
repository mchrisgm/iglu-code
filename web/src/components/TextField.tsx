import { useId, type InputHTMLAttributes } from 'react'
import { Icon } from './Icon'

type Props = InputHTMLAttributes<HTMLInputElement> & {
  label: string
  help?: string
  /** What is wrong and how to fix it. Replaces the help text. */
  error?: string
}

/** A labelled text input with help and error text wired up for screen readers. */
export function TextField({ label, help, error, className = '', ...rest }: Props) {
  const id = useId()
  const noteId = `${id}-note`
  return (
    <div className={`field ${className}`}>
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <input id={id} className="field__input" aria-invalid={error ? true : undefined} aria-describedby={error || help ? noteId : undefined} {...rest} />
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
