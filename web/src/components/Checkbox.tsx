import { useId, type InputHTMLAttributes, type ReactNode } from 'react'

type Props = Omit<InputHTMLAttributes<HTMLInputElement>, 'type'> & {
  label: ReactNode
  /** Said after the label by screen readers: what the box means, or why it is unavailable. */
  note?: ReactNode
}

/** A labelled checkbox. The note describes it without becoming part of its name. */
export function Checkbox({ label, note, className = '', ...rest }: Props) {
  const id = useId()
  const noteId = `${id}-note`
  return (
    <div className={`check ${className}`}>
      <input id={id} type="checkbox" className="check__box" aria-describedby={note ? noteId : undefined} {...rest} />
      <label className="check__label" htmlFor={id}>
        {label}
      </label>
      {note && (
        <p id={noteId} className="check__note">
          {note}
        </p>
      )}
    </div>
  )
}
