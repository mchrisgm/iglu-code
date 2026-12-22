import { useId, type TextareaHTMLAttributes } from 'react'
import { Icon } from './Icon'

type Props = TextareaHTMLAttributes<HTMLTextAreaElement> & {
  label: string
  help?: string
  /** What is wrong and how to fix it. Replaces the help text. */
  error?: string
}

/** A labelled text input of several lines, with help and error text wired up as TextField does. */
export function TextArea({ label, help, error, className = '', ...rest }: Props) {
  const id = useId()
  const noteId = `${id}-note`
  return (
    <div className={`field ${className}`}>
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <textarea id={id} className="field__input field__input--area" aria-invalid={error ? true : undefined} aria-describedby={error || help ? noteId : undefined} {...rest} />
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
