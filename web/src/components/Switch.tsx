import { useId, type InputHTMLAttributes, type ReactNode } from 'react'

type Props = Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'role'> & {
  label: ReactNode
  /** What it does, or why it waits. Describes the switch without becoming part of its name. */
  note?: ReactNode
}

/** Something that is on or off, as a row: its name on the left, the switch on the right. The whole row can be pressed. */
export function Switch({ label, note, className = '', ...rest }: Props) {
  const id = useId()
  return (
    <label className={`switch ${className}`}>
      <span className="switch__text">
        <span id={`${id}-label`} className="switch__label">
          {label}
        </span>
        {note && (
          <span id={`${id}-note`} className="switch__note">
            {note}
          </span>
        )}
      </span>
      <input type="checkbox" role="switch" className="switch__input" aria-labelledby={`${id}-label`} aria-describedby={note ? `${id}-note` : undefined} {...rest} />
    </label>
  )
}
