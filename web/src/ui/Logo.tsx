import { indigo, neutral } from '../design/tokens'

interface LogoProps {
  /** The side of the square, in pixels. */
  readonly size?: number
}

/**
 * The product's mark: two white airmail stripes on the indigo tile. It is
 * decoration beside the product's name, so it has no name of its own. The same
 * drawing is public/favicon.svg.
 */
export function Logo({ size = 24 }: LogoProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden focusable="false">
      <rect width="32" height="32" rx="8" fill={indigo.base} />
      <path d="M5.44,23.97 L10.02,23.97 L17.64,10.78 L13.06,10.78 Z M14.36,21.22 L18.94,21.22 L26.56,8.03 L21.98,8.03 Z" fill={neutral[0]} />
    </svg>
  )
}
