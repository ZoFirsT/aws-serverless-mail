import { Caption1, Text, makeStyles, tokens } from '@fluentui/react-components'
import { CheckmarkCircle16Regular, Clock16Regular, ErrorCircle16Regular, Warning16Regular } from '@fluentui/react-icons'
import type { ReactElement } from 'react'
import type { RecipientState } from '../api/types'
import { formatFullDate } from './format'

const useStyles = makeStyles({
  section: {
    display: 'flex',
    flexDirection: 'column',
    gap: tokens.spacingVerticalXS,
    padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalL}`,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
    backgroundColor: tokens.colorNeutralBackground2,
  },
  list: { listStyleType: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalXXS },
  row: { display: 'flex', flexWrap: 'wrap', alignItems: 'baseline', columnGap: tokens.spacingHorizontalS },
  address: { fontWeight: tokens.fontWeightSemibold },
  state: { display: 'inline-flex', alignItems: 'center', gap: tokens.spacingHorizontalXXS },
  danger: { color: tokens.colorStatusDangerForeground1 },
  warning: { color: tokens.colorStatusWarningForeground1 },
  success: { color: tokens.colorStatusSuccessForeground1 },
  muted: { color: tokens.colorNeutralForeground3 },
  // A remote server's reply can be long and unbroken.
  detail: { color: tokens.colorNeutralForeground3, overflowWrap: 'anywhere' },
})

type Tone = 'danger' | 'warning' | 'success'

interface StatusLook {
  readonly label: string
  readonly tone: Tone
  readonly icon: ReactElement
  /** Problems sort first. */
  readonly rank: number
}

const LOOKS: Readonly<Record<string, StatusLook>> = {
  complained: { label: 'Marked as spam', tone: 'danger', icon: <Warning16Regular aria-hidden />, rank: 4 },
  bounced: { label: 'Not delivered', tone: 'danger', icon: <ErrorCircle16Regular aria-hidden />, rank: 3 },
  rejected: { label: 'Not sent', tone: 'danger', icon: <ErrorCircle16Regular aria-hidden />, rank: 3 },
  delayed: { label: 'Delayed', tone: 'warning', icon: <Clock16Regular aria-hidden />, rank: 2 },
  delivered: { label: 'Delivered', tone: 'success', icon: <CheckmarkCircle16Regular aria-hidden />, rank: 1 },
}
const UNKNOWN: StatusLook = { label: 'Unknown', tone: 'warning', icon: <Clock16Regular aria-hidden />, rank: 0 }

interface DeliveryStatusProps {
  readonly delivery?: Readonly<Record<string, RecipientState>>
}

/**
 * How far each recipient's copy of a sent message got, as SES reported it
 * (#20). A receiving server's reply is shown as plain text: it comes from
 * outside.
 */
export function DeliveryStatus({ delivery }: DeliveryStatusProps) {
  const styles = useStyles()
  const rows = Object.entries(delivery ?? {})
    .map(([address, state]) => ({ address, state, look: LOOKS[state.status] ?? UNKNOWN }))
    .sort((a, b) => b.look.rank - a.look.rank || a.address.localeCompare(b.address))
  if (rows.length === 0) {
    return null
  }
  return (
    <section className={styles.section} aria-label="Delivery">
      <Caption1 className={styles.muted}>Delivery</Caption1>
      <ul className={styles.list}>
        {rows.map(({ address, state, look }) => (
          <li key={address} className={styles.row}>
            <Text size={200} className={styles.address}>
              {address}
            </Text>
            <Text size={200} className={`${styles.state} ${styles[look.tone]}`}>
              {look.icon} {look.label}
            </Text>
            <Caption1 className={styles.muted}>{formatFullDate(state.at)}</Caption1>
            {state.detail && <Caption1 className={styles.detail}>{state.detail}</Caption1>}
          </li>
        ))}
      </ul>
    </section>
  )
}
