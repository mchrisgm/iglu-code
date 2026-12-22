import type { AnchorHTMLAttributes, ButtonHTMLAttributes } from 'react'
import { Icon, type IconName } from './Icon'

type Props = ButtonHTMLAttributes<HTMLButtonElement> & {
  /** One primary per view; `danger` only for destructive actions. */
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger'
  icon?: IconName
  /** Shows a spinner and blocks clicks while keeping the button focusable. */
  loading?: boolean
}

/** A button. Extra props such as `data-tour` pass through to the element. */
export function Button({ variant = 'secondary', icon, loading = false, className = '', children, onClick, ...rest }: Props) {
  return (
    <button
      type="button"
      className={`btn btn--${variant} ${children ? '' : 'btn--icon'} ${className}`}
      aria-busy={loading || undefined}
      aria-disabled={loading || undefined}
      onClick={loading ? (e) => e.preventDefault() : onClick} // so a form is not sent twice either
      {...rest}
    >
      {loading ? <Icon name="spinner" className="icon--spin" /> : icon && <Icon name={icon} />}
      {children}
    </button>
  )
}

/** A link that looks like a button, for actions that navigate. */
export function ButtonLink({
  variant = 'secondary',
  icon,
  className = '',
  children,
  ...rest
}: AnchorHTMLAttributes<HTMLAnchorElement> & { variant?: Props['variant']; icon?: IconName }) {
  return (
    <a className={`btn btn--${variant} ${className}`} {...rest}>
      {icon && <Icon name={icon} />}
      {children}
    </a>
  )
}
