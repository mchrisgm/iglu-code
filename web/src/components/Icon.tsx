import type { SVGProps } from 'react'

// Authored 16 px icons, one stroke weight. Add a path here when a screen needs one.
const paths = {
  play: 'M5 3.5v9l7-4.5z',
  stop: 'M4.5 4.5h7v7h-7z',
  pause: 'M5.5 3.5v9M10.5 3.5v9',
  alert: 'M8 2.5 14 13H2zM8 6.5v3M8 11.2v.1',
  info: 'M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM8 7.5v3.5M8 5v.1',
  close: 'M4 4l8 8M12 4l-8 8',
  retry: 'M13 8a5 5 0 1 1-1.5-3.5M13 3v2.5h-2.5',
  inbox: 'M2.5 9.5 4 3.5h8l1.5 6v3h-11zM2.5 9.5H6l.7 1.5h2.6L10 9.5h3.5',
  chevron: 'M6 4l4 4-4 4',
  lock: 'M4.5 7.5h7v6h-7zM6 7.5v-2a2 2 0 0 1 4 0v2',
  spinner: 'M8 2.5A5.5 5.5 0 1 1 2.5 8',
  bell: 'M4 11V7a4 4 0 0 1 8 0v4l1.5 1.5h-11zM6.5 13.5a1.5 1.5 0 0 0 3 0',
  plus: 'M8 3v10M3 8h10',
  check: 'M3.5 8.5l3 3 6-7',
  open: 'M9 3h4v4M13 3 7.5 8.5M11.5 9.5v3.5h-8.5v-8.5h3.5',
  search: 'M7 12A5 5 0 1 0 7 2a5 5 0 0 0 0 10zM10.6 10.6 14 14',
  help: 'M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM6.2 6.4a1.8 1.8 0 1 1 2.6 1.6c-.5.3-.8.6-.8 1.2v.3M8 11.2v.1',
  people: 'M6 7.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM2.5 13a3.5 3.5 0 0 1 7 0M10.5 7a1.75 1.75 0 1 0 0-3.5M11.5 9.5a3 3 0 0 1 2.5 3',
  globe: 'M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM2 8h12M8 2c-2 2-2 10 0 12M8 2c2 2 2 10 0 12',
  drive: 'M2.5 9h11v4h-11zM2.5 9 4 3h8l1.5 6M11 11v.1',
  database: 'M3 4c0-2 10-2 10 0s-10 2-10 0v8c0 2 10 2 10 0V4M3 8c0 2 10 2 10 0',
  storage: 'M2.5 3h11v3h-11zM3.5 6v7h9V6M6.5 8.5h3',
  api: 'M5.5 4 2 8l3.5 4M10.5 4 14 8l-3.5 4',
  clipboard: 'M4 3.5h8v10h-8zM6 2.5h4v2h-4z',
  files: 'M2.5 4h4l1.5 1.5h5.5v7.5h-11zM8 11V8M6.5 9.3 8 7.8l1.5 1.5',
  keyboard: 'M2 4.5h12v7h-12zM4.5 7v.1M7 7v.1M9 7v.1M11.5 7v.1M5 9.3h6',
  keycap: 'M3 3h10v10h-10zM6 10h4',
  expand: 'M3 6V3h3M10 3h3v3M13 10v3h-3M6 13H3v-3',
} as const

/** Names of the icons in the set. */
export type IconName = keyof typeof paths

/** A decorative icon. Pair it with visible text or give the control an aria-label. */
export function Icon({ name, className = '', ...rest }: { name: IconName } & SVGProps<SVGSVGElement>) {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" className={`icon ${className}`} {...rest}>
      <path d={paths[name]} />
    </svg>
  )
}
