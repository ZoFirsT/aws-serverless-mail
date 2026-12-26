import { makeStyles, mergeClasses } from '@fluentui/react-components'
import { useId } from 'react'
import { mesh } from '../design/tokens'
import { useColorSchemeChoice } from '../shell/useColorScheme'

const useStyles = makeStyles({
  // Behind whatever stands on it, and never in the way of the pointer.
  root: { position: 'absolute', top: 0, left: 0, width: '100%', height: '100%', pointerEvents: 'none' },
  // On navy the same colors would glare, and white words must stay readable on them.
  dark: { opacity: 0.32 },
  // Where controls stand on it: the colors stay back, so an indigo button still stands out.
  soft: { opacity: 0.42 },
  softDark: { opacity: 0.2 },
})

/** Each blob of color: where it sits in the 1200 × 600 drawing, and how far it reaches. */
const BLOBS = [
  { color: mesh.sherbet, cx: 420, cy: 60, rx: 260, ry: 150 },
  { color: mesh.lavender, cx: 640, cy: 250, rx: 280, ry: 190 },
  { color: mesh.indigo, cx: 940, cy: 110, rx: 260, ry: 210 },
  { color: mesh.ruby, cx: 1140, cy: 340, rx: 190, ry: 170 },
  { color: mesh.magenta, cx: 830, cy: 420, rx: 210, ry: 120 },
  { color: mesh.cream, cx: 130, cy: 320, rx: 330, ry: 230 },
] as const

/**
 * The gradient mesh: soft blobs of color, washed together by a blur. It is
 * decoration, drawn by the page itself, so it loads nothing from anywhere.
 * Its box fills the nearest positioned parent.
 */
export function GradientMesh({ className, soft = false }: { readonly className?: string; readonly soft?: boolean }) {
  const styles = useStyles()
  const blur = useId()
  const dark = useColorSchemeChoice()?.dark
  // Cream lightens a white page, but on navy it only turns grey.
  const blobs = dark ? BLOBS.filter((blob) => blob.color !== mesh.cream) : BLOBS
  return (
    <svg className={mergeClasses(styles.root, soft && styles.soft, dark && (soft ? styles.softDark : styles.dark), className)} viewBox="0 0 1200 600" preserveAspectRatio="xMidYMid slice" aria-hidden focusable="false">
      <filter id={blur} x="-50%" y="-50%" width="200%" height="200%">
        <feGaussianBlur stdDeviation="70" />
      </filter>
      <g filter={`url(#${blur})`}>
        {blobs.map((blob) => (
          <ellipse key={blob.color} cx={blob.cx} cy={blob.cy} rx={blob.rx} ry={blob.ry} fill={blob.color} />
        ))}
      </g>
    </svg>
  )
}
