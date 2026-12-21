import { neutral, orange } from '../design/tokens'

interface LogoProps {
  /** The side of the square, in pixels. */
  readonly size?: number
}

/**
 * The product's mark: an ink envelope on the orange tile. It is decoration
 * beside the product's name, so it has no name of its own. The same drawing
 * is public/favicon.svg.
 */
export function Logo({ size = 24 }: LogoProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden focusable="false">
      <rect width="32" height="32" rx="8" fill={orange[500]} />
      <path d="M7 11.5A2.5 2.5 0 0 1 9.5 9h13a2.5 2.5 0 0 1 2.5 2.5v9a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 7 20.5z" fill={neutral[950]} />
      <path d="m9 12 7 5.2 7-5.2" fill="none" stroke={orange[500]} strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}
