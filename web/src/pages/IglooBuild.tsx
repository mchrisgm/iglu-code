// The courses of an igloo, bottom to top, as the left and right end of each block.
// The dome's edge cuts the outer ones; the tunnel stands in front of the lowest two.
const courses: { top: number; bottom: number; blocks: [number, number][] }[] = [
  { top: 56, bottom: 76, blocks: [[0, 22], [106, 128], [22, 46], [82, 106]] }, // prettier-ignore
  { top: 37, bottom: 56, blocks: [[0, 32], [96, 128], [32, 64], [64, 96]] }, // prettier-ignore
  { top: 21, bottom: 37, blocks: [[0, 46], [82, 128], [46, 82]] }, // prettier-ignore
  { top: 0, bottom: 21, blocks: [[0, 128]] }, // prettier-ignore
]
const blocks = courses.flatMap((c) => c.blocks.map(([left, right]) => ({ x: left, y: c.top, width: right - left, height: c.bottom - c.top })))

/**
 * An igloo that is built while Iglu is set up: each page adds blocks, and the
 * light inside goes on at the end. It repeats what the page says in words, so
 * it is hidden from screen readers.
 */
export function IglooBuild({ step, steps, lit = false }: { step: number; steps: number; lit?: boolean }) {
  const parts = blocks.length + 1 // the tunnel is the last
  const built = lit ? parts : Math.round((step / steps) * parts)
  return (
    <svg className={`build ${lit ? 'build--lit' : ''}`} viewBox="0 0 128 80" aria-hidden="true">
      <clipPath id="build-dome">
        <path d="M6 76a58 58 0 0 1 116 0z" />
      </clipPath>
      <path className="build__plan" d="M6 76a58 58 0 0 1 116 0" />
      <g clipPath="url(#build-dome)">
        {blocks.slice(0, built).map((b) => (
          <rect key={`${b.x}-${b.y}`} className="build__block" {...b} />
        ))}
      </g>
      {built > 0 && <path className="build__ground" d="M0 76h128" />}
      {built === parts && (
        <>
          <path className="build__edge" d="M6 76a58 58 0 0 1 116 0" />
          <path className="build__tunnel" d="M42 76V63a22 22 0 0 1 44 0v13z" />
          <path className="build__door" d="M51 76V64a13 13 0 0 1 26 0v12z" />
        </>
      )}
    </svg>
  )
}
