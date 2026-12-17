/**
 * The Iglu mark: an igloo drawn inline, coloured by the surrounding text
 * colour. Pass an empty `title` where text beside it already says "Iglu".
 */
export function Logo({ size = 28, title = 'Iglu' }: { size?: number; title?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" {...(title ? { role: 'img', 'aria-label': title } : { 'aria-hidden': true })} fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round">
      {/* dome */}
      <path d="M3 25a13 13 0 0 1 26 0z" />
      {/* snow blocks */}
      <path d="M5.2 18h21.6M9.6 12.6h12.8M16 12.6V18M10 18v7M22 18v7" />
      {/* doorway */}
      <path d="M13 25v-2.5a3 3 0 0 1 6 0V25" />
    </svg>
  )
}
