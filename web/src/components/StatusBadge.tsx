import { Icon, type IconName } from './Icon'

const icons = { running: 'play', neutral: 'stop', info: 'info', danger: 'alert', done: 'check', success: 'check' } satisfies Record<string, IconName>

/** A status as an icon and a word together, so it never relies on colour alone. */
export function StatusBadge({ tone, children }: { tone: keyof typeof icons; children: string }) {
  return (
    <span className={`badge badge--${tone}`}>
      <Icon name={icons[tone]} />
      {children}
    </span>
  )
}
