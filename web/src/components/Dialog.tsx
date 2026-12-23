import { useEffect, useId, useRef, type ReactNode, type SyntheticEvent } from 'react'
import { Button } from './Button'

type Props = {
  open: boolean
  onClose: () => void
  title: string
  children: ReactNode
  /** Action buttons, primary last. */
  footer?: ReactNode
  /** Large: wide on a desk, a full-screen sheet on a phone. */
  size?: 'large'
  /** Escape was pressed; call preventDefault() to keep the dialog open, as for unsaved changes. */
  onCancel?: (event: SyntheticEvent<HTMLDialogElement>) => void
  /** False leaves out the Close button, for a step that must be answered; pair it with onCancel. */
  closable?: boolean
}

/**
 * A modal dialog on the native <dialog>, which supplies the focus trap, Escape
 * to close, an inert page behind it and focus return to the opener.
 */
export function Dialog({ open, onClose, title, children, footer, size, onCancel, closable = true }: Props) {
  const ref = useRef<HTMLDialogElement>(null)
  const closing = useRef(false)
  const titleId = useId()

  useEffect(() => {
    const el = ref.current
    if (!el) return
    if (open && !el.open) el.showModal()
    if (!open && el.open) {
      closing.current = true
      el.close()
    }
  }, [open])

  // The browser says that a dialog closed a moment after it did. When it is open
  // again by then, that is about the last time, not the person closing this one.
  const closed = () => {
    const late = closing.current && open
    closing.current = false
    if (!late) onClose()
  }

  // React also bubbles these from a dialog opened inside this one, and a file picker's cancel bubbles by itself.
  const own = (run?: (e: SyntheticEvent<HTMLDialogElement>) => void) => (e: SyntheticEvent<HTMLDialogElement>) => e.target === e.currentTarget && run?.(e)
  return (
    <dialog ref={ref} className={size ? `dialog dialog--${size}` : 'dialog'} aria-labelledby={titleId} onClose={own(closed)} onCancel={own(onCancel)}>
      <header className="dialog__header">
        <h2 id={titleId}>{title}</h2>
        {closable && <Button variant="ghost" icon="close" aria-label="Close" onClick={onClose} />}
      </header>
      <div className="dialog__body">{children}</div>
      {footer && <footer className="dialog__footer">{footer}</footer>}
    </dialog>
  )
}
