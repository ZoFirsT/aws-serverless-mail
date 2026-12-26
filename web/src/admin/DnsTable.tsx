import {
  Button,
  Caption1,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Checkmark16Regular, Copy16Regular } from '@fluentui/react-icons'
import { useI18n } from '../i18n/useI18n'
import { useNarrow } from '../shell/useNarrow'
import { stateLabel } from './dnsSetup'
import { purposeLabel } from './labels'
import type { DnsRecord } from './types'
import { WideTable } from './WideTable'
import { StatusIndicator } from '../ui/StatusIndicator'

const useStyles = makeStyles({
  table: { minWidth: '880px' },
  state: { display: 'grid', justifyItems: 'start', gap: tokens.spacingVerticalXXS, padding: `${tokens.spacingVerticalXS} 0` },
  value: { fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, overflowWrap: 'anywhere' },
  narrow: { width: '72px' },
  // Fixed, so that the name and the value, the long ones, share what is left.
  purpose: { width: '168px' },
  status: { width: '132px' },
  copy: { width: '48px' },
  srOnly: {
    position: 'absolute',
    width: '1px',
    height: '1px',
    overflow: 'hidden',
    clip: 'rect(0 0 0 0)',
    whiteSpace: 'nowrap',
  },
})

function recordKey(record: DnsRecord): string {
  return `${record.type} ${record.name} ${record.priority ?? ''} ${record.value}`
}

export interface DnsTableProps {
  readonly label: string
  readonly records: readonly DnsRecord[]
  /** The key of the value copied last, and a way to copy one. */
  readonly copied: string | undefined
  readonly copy: (key: string, value: string) => Promise<void>
}

/** DNS records to publish, with what was found of each. */
export function DnsTable({ label, records, copied, copy }: DnsTableProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const narrow = useNarrow()
  return (
    <WideTable aria-label={label} size="small" className={styles.table}>
      <TableHeader>
        <TableRow>
          <TableHeaderCell className={styles.narrow}>{t.admin.type}</TableHeaderCell>
          <TableHeaderCell>{t.admin.dns.name}</TableHeaderCell>
          <TableHeaderCell>{t.admin.dns.value}</TableHeaderCell>
          <TableHeaderCell className={styles.narrow}>{t.admin.dns.priority}</TableHeaderCell>
          <TableHeaderCell className={styles.purpose}>{t.admin.dns.purpose}</TableHeaderCell>
          <TableHeaderCell className={styles.status}>{t.admin.status}</TableHeaderCell>
          <TableHeaderCell className={styles.copy}>
            <span className={styles.srOnly}>{t.admin.dns.copy}</span>
          </TableHeaderCell>
        </TableRow>
      </TableHeader>
      <TableBody>
        {records.map((record) => {
          const key = recordKey(record)
          const isCopied = copied === key
          const target = `${record.type} ${record.name}`
          const state = stateLabel(record, t.admin.dns)
          return (
            <TableRow key={key}>
              <TableCell data-label={t.admin.type}>{record.type}</TableCell>
              <TableCell className={styles.value} data-label={t.admin.dns.name} data-wide>
                {record.name}
              </TableCell>
              <TableCell className={styles.value} data-label={t.admin.dns.value} data-wide>
                {record.value}
              </TableCell>
              {/* Most records have no priority: on a card, an empty line says nothing. */}
              {(!narrow || record.priority !== undefined) && <TableCell data-label={t.admin.dns.priority}>{record.priority ?? ''}</TableCell>}
              <TableCell data-label={t.admin.dns.purpose}>{purposeLabel(record.purpose, t.admin)}</TableCell>
              <TableCell data-label={t.admin.status} data-wide>
                <div className={styles.state}>
                  <StatusIndicator color={state.color}>
                    {state.text}
                  </StatusIndicator>
                  {state.hint && <Caption1>{state.hint}</Caption1>}
                </div>
              </TableCell>
              <TableCell data-wide>
                <Button
                  appearance={narrow ? 'secondary' : 'subtle'}
                  size="small"
                  icon={isCopied ? <Checkmark16Regular /> : <Copy16Regular />}
                  aria-label={isCopied ? t.admin.dns.copiedValue(target) : t.admin.dns.copyValue(target)}
                  onClick={() => void copy(key, record.value)}
                >
                  {/* A lone icon at the foot of a card would not say what it copies. */}
                  {narrow ? t.admin.dns.copy : undefined}
                </Button>
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </WideTable>
  )
}
