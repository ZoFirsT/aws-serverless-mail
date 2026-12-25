import { type BadgeProps, makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import { CheckmarkCircle16Filled, Clock16Regular, ErrorCircle16Filled, Info16Filled, SubtractCircle16Filled, Warning16Filled } from '@fluentui/react-icons'
import type { ReactElement, ReactNode } from 'react'
import { radius } from '../design/tokens'

/** The states a thing can be in; the names are Fluent's, so a label made for a badge fits. */
export type StatusColor = NonNullable<BadgeProps['color']>

type Tone = 'success' | 'danger' | 'warning' | 'info' | 'pending' | 'stopped'

const TONES: Readonly<Record<StatusColor, Tone>> = {
  success: 'success',
  danger: 'danger',
  important: 'danger',
  severe: 'stopped',
  warning: 'warning',
  brand: 'info',
  informative: 'pending',
  subtle: 'pending',
}

const ICONS: Readonly<Record<Tone, ReactElement>> = {
  success: <CheckmarkCircle16Filled />,
  danger: <ErrorCircle16Filled />,
  warning: <Warning16Filled />,
  info: <Info16Filled />,
  pending: <Clock16Regular />,
  stopped: <SubtractCircle16Filled />,
}

const useStyles = makeStyles({
  // A tag in the state's own tint.
  root: {
    display: 'inline-flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalXS,
    whiteSpace: 'nowrap',
    padding: `0 ${tokens.spacingHorizontalSNudge}`,
    minHeight: '22px',
    borderRadius: radius.pill,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
  },
  icon: { display: 'flex', flexShrink: 0 },
  success: { color: tokens.colorStatusSuccessForeground1, backgroundColor: tokens.colorStatusSuccessBackground1 },
  danger: { color: tokens.colorStatusDangerForeground1, backgroundColor: tokens.colorStatusDangerBackground1 },
  warning: { color: tokens.colorStatusWarningForeground1, backgroundColor: tokens.colorStatusWarningBackground1 },
  info: { color: tokens.colorBrandForeground2, backgroundColor: tokens.colorBrandBackground2 },
  pending: { color: tokens.colorNeutralForeground2, backgroundColor: tokens.colorNeutralBackground3 },
  stopped: { color: tokens.colorStatusDangerForeground1, backgroundColor: tokens.colorStatusDangerBackground1 },
})

interface StatusIndicatorProps {
  readonly color?: StatusColor
  readonly children: ReactNode
}

/**
 * The state of a domain, a mailbox or a DNS record: an icon and a word in the
 * state's colour. The icon differs by state, so colour is never the only sign.
 */
export function StatusIndicator({ color = 'subtle', children }: StatusIndicatorProps) {
  const styles = useStyles()
  const tone = TONES[color]
  return (
    <span className={mergeClasses(styles.root, styles[tone])}>
      <span className={styles.icon} aria-hidden>
        {ICONS[tone]}
      </span>
      {children}
    </span>
  )
}
