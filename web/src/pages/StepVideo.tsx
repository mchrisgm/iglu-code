import { useId } from 'react'

/** A step's video (spec §29.3), from the firm's own host, with its words under it. It never plays by itself. */
export function StepVideo({ src, caption }: { src: string; caption?: string }) {
  const words = useId()
  return (
    <figure className="tutorial__video">
      <video controls preload="metadata" src={src} aria-label="Video for this step" aria-describedby={caption && words} />
      {caption && <figcaption id={words}>{caption}</figcaption>}
    </figure>
  )
}
