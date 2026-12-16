import {
  Button,
  Caption1,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Table,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { ArrowDownload20Regular, Checkmark16Regular, Copy16Regular, Copy20Regular } from '@fluentui/react-icons'
import { useEffect, useState } from 'react'
import { saveTextFile } from '../browser'
import { adminErrorMessage, purposeLabel } from './labels'
import { isHostname } from './routes'
import { useProvisionDomain } from './queries'
import type { DnsRecord, DomainDetail } from './types'
import { useI18n } from '../i18n/useI18n'

const COPIED_MS = 2000
const BIND_KEY = 'bind'

const useStyles = makeStyles({
  stack: { display: 'grid', gap: tokens.spacingVerticalM },
  toolbar: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS, flexWrap: 'wrap' },
  hint: { color: tokens.colorNeutralForeground3, flexGrow: 1 },
  value: { fontFamily: tokens.fontFamilyMonospace, wordBreak: 'break-all' },
  narrow: { width: '72px' },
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

/** The domain names the file when it is a plain host name, as it always should be. */
function zoneFileName(name: string): string {
  return isHostname(name) ? `${name}.zone` : 'dns.zone'
}

interface DnsRecordsProps {
  readonly detail: DomainDetail
  readonly isSuperAdmin: boolean
}

export function DnsRecords({ detail, isSuperAdmin }: DnsRecordsProps) {
  if (!detail.dns) {
    return <DnsPending name={detail.domain.name} isSuperAdmin={isSuperAdmin} />
  }
  return <DnsTable name={detail.domain.name} records={detail.dns.records} bind={detail.dns.bind} />
}

interface DnsTableProps {
  readonly name: string
  readonly records: readonly DnsRecord[]
  readonly bind: string
}

function DnsTable({ name, records, bind }: DnsTableProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const [copied, setCopied] = useState<string | undefined>()
  const [copyFailed, setCopyFailed] = useState(false)

  useEffect(() => {
    if (copied === undefined) {
      return undefined
    }
    const timer = setTimeout(() => setCopied(undefined), COPIED_MS)
    return () => clearTimeout(timer)
  }, [copied])

  async function copy(key: string, text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text)
      setCopyFailed(false)
      setCopied(key)
    } catch {
      setCopyFailed(true)
    }
  }

  return (
    <div className={styles.stack}>
      <div className={styles.toolbar}>
        <Caption1 className={styles.hint}>{t.admin.dns.publish}</Caption1>
        <Button icon={copied === BIND_KEY ? <Checkmark16Regular /> : <Copy20Regular />} onClick={() => void copy(BIND_KEY, bind)}>
          {copied === BIND_KEY ? t.admin.dns.copied : t.admin.dns.copyBind}
        </Button>
        <Button icon={<ArrowDownload20Regular />} onClick={() => saveTextFile(zoneFileName(name), bind)}>
          {t.admin.dns.downloadBind}
        </Button>
      </div>
      <span role="status" className={styles.srOnly}>
        {copied === undefined ? '' : t.admin.dns.copiedToClipboard}
      </span>
      {copyFailed && (
        <MessageBar intent="warning">
          <MessageBarBody>{t.admin.dns.copyFailed}</MessageBarBody>
        </MessageBar>
      )}
      <Table aria-label={t.admin.tabs.dns} size="small">
        <TableHeader>
          <TableRow>
            <TableHeaderCell className={styles.narrow}>{t.admin.type}</TableHeaderCell>
            <TableHeaderCell>{t.admin.dns.name}</TableHeaderCell>
            <TableHeaderCell>{t.admin.dns.value}</TableHeaderCell>
            <TableHeaderCell className={styles.narrow}>{t.admin.dns.priority}</TableHeaderCell>
            <TableHeaderCell>{t.admin.dns.purpose}</TableHeaderCell>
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
            return (
              <TableRow key={key}>
                <TableCell>{record.type}</TableCell>
                <TableCell className={styles.value}>{record.name}</TableCell>
                <TableCell className={styles.value}>{record.value}</TableCell>
                <TableCell>{record.priority ?? ''}</TableCell>
                <TableCell>{purposeLabel(record.purpose, t.admin)}</TableCell>
                <TableCell>
                  <Button
                    appearance="subtle"
                    size="small"
                    icon={isCopied ? <Checkmark16Regular /> : <Copy16Regular />}
                    aria-label={isCopied ? t.admin.dns.copiedValue(target) : t.admin.dns.copyValue(target)}
                    onClick={() => void copy(key, record.value)}
                  />
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </div>
  )
}

function DnsPending({ name, isSuperAdmin }: { readonly name: string; readonly isSuperAdmin: boolean }) {
  const { t } = useI18n()
  const styles = useStyles()
  const provision = useProvisionDomain(name)
  return (
    <div className={styles.stack}>
      <MessageBar intent="info">
        <MessageBarBody>
          SES has not given this domain its DKIM records yet, so there is nothing to publish.
          {isSuperAdmin ? ' Set up its SES identity again to finish.' : ' Ask a platform admin to finish setting it up.'}
        </MessageBarBody>
        {isSuperAdmin && (
          <MessageBarActions>
            <Button size="small" onClick={() => provision.mutate()} disabled={provision.isPending}>
              {t.admin.dns.setUpIdentity}
            </Button>
          </MessageBarActions>
        )}
      </MessageBar>
      {provision.data?.dnsPending && (
        <MessageBar intent="warning">
          <MessageBarBody>{t.admin.dns.noDkim}</MessageBarBody>
        </MessageBar>
      )}
      {provision.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{adminErrorMessage(provision.error, t.admin)}</MessageBarBody>
        </MessageBar>
      )}
    </div>
  )
}
