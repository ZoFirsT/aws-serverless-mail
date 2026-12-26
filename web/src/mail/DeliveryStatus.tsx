import { Caption1, Text, makeStyles, tokens, useId } from '@fluentui/react-components'
import { CheckmarkCircle16Regular, Clock16Regular, ErrorCircle16Regular, Warning16Regular } from '@fluentui/react-icons'
import type { ReactElement } from 'react'
import type { RecipientState } from '../api/types'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { formatFullDate } from './format'
import { useI18n } from '../i18n/useI18n'
import type { Messages } from '../i18n/messages'

const useStyles = makeStyles({
  section: {
    display: 'flex',
    flexDirection: 'column',
    gap: tokens.spacingVerticalXS,
    flexShrink: 0,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalXXXL}`,
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL}` },
    backgroundColor: tokens.colorNeutralBackground2,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  list: { listStyleType: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalXXS },
  row: { display: 'flex', flexWrap: 'wrap', alignItems: 'baseline', columnGap: tokens.spacingHorizontalS },
  address: { fontWeight: tokens.fontWeightSemibold, overflowWrap: 'anywhere' },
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
  readonly label: keyof Omit<Messages['delivery'], 'title' | 'unknown'> | undefined
  readonly tone: Tone
  readonly icon: ReactElement
  /** Problems sort first. */
  readonly rank: number
}

const LOOKS: Readonly<Record<string, StatusLook>> = {
  complained: { label: 'complained', tone: 'danger', icon: <Warning16Regular aria-hidden />, rank: 4 },
  bounced: { label: 'bounced', tone: 'danger', icon: <ErrorCircle16Regular aria-hidden />, rank: 3 },
  rejected: { label: 'rejected', tone: 'danger', icon: <ErrorCircle16Regular aria-hidden />, rank: 3 },
  delayed: { label: 'delayed', tone: 'warning', icon: <Clock16Regular aria-hidden />, rank: 2 },
  delivered: { label: 'delivered', tone: 'success', icon: <CheckmarkCircle16Regular aria-hidden />, rank: 1 },
}
/** A state this app does not know yet is shown by name (no label), with the problems. */
const UNKNOWN_LOOK: StatusLook = { label: undefined, tone: 'warning', icon: <Warning16Regular aria-hidden />, rank: 3 }

function lookOf(status: string): StatusLook {
  return Object.hasOwn(LOOKS, status) ? LOOKS[status]! : UNKNOWN_LOOK
}

/** Bidi controls could make a remote server's text read differently from what it says. */
const BIDI_CONTROLS = /[\u202A-\u202E\u2066-\u2069]/g

function plain(text: string): string {
  return text.replace(BIDI_CONTROLS, '')
}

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
  const { t, locale } = useI18n()
  const titleId = useId('delivery-title')
  const rows = Object.entries(delivery ?? {})
    .map(([key, state]) => ({ key, address: plain(key), state, look: lookOf(state.status) }))
    .sort((a, b) => b.look.rank - a.look.rank || a.address.localeCompare(b.address))
  if (rows.length === 0) {
    return null
  }
  return (
    <section className={styles.section} aria-labelledby={titleId}>
      <Caption1 id={titleId} className={styles.muted}>
        {t.delivery.title}
      </Caption1>
      {/* Safari drops the list role of a list without bullets unless it is set. */}
      <ul className={styles.list} role="list">
        {rows.map(({ key, address, state, look }) => (
          <li key={key} className={styles.row}>
            <Text size={200} className={styles.address}>
              {address}
            </Text>
            <Text size={200} className={`${styles.state} ${styles[look.tone]}`}>
              {look.icon} {look.label ? t.delivery[look.label] : t.delivery.unknown(plain(state.status))}
            </Text>
            <Caption1 className={styles.muted}>{formatFullDate(state.at, locale)}</Caption1>
            {state.detail && <Caption1 className={styles.detail}>{plain(state.detail)}</Caption1>}
          </li>
        ))}
      </ul>
    </section>
  )
}
