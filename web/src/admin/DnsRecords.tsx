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
import { errorMessage } from '../api/client'
import { saveTextFile } from '../browser'
import { purposeLabel } from './labels'
import { isHostname } from './routes'
import { useProvisionDomain } from './queries'
import type { DnsRecord, DomainDetail } from './types'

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
        <Caption1 className={styles.hint}>Publish these records at your DNS host, as they are. Proxying must be off.</Caption1>
        <Button icon={copied === BIND_KEY ? <Checkmark16Regular /> : <Copy20Regular />} onClick={() => void copy(BIND_KEY, bind)}>
          {copied === BIND_KEY ? 'Copied' : 'Copy as BIND'}
        </Button>
        <Button icon={<ArrowDownload20Regular />} onClick={() => saveTextFile(zoneFileName(name), bind)}>
          Download BIND file
        </Button>
      </div>
      <span role="status" className={styles.srOnly}>
        {copied === undefined ? '' : 'Copied to the clipboard.'}
      </span>
      {copyFailed && (
        <MessageBar intent="warning">
          <MessageBarBody>The browser did not allow copying. Select the text and copy it yourself.</MessageBarBody>
        </MessageBar>
      )}
      <Table aria-label="DNS records" size="small">
        <TableHeader>
          <TableRow>
            <TableHeaderCell className={styles.narrow}>Type</TableHeaderCell>
            <TableHeaderCell>Name</TableHeaderCell>
            <TableHeaderCell>Value</TableHeaderCell>
            <TableHeaderCell className={styles.narrow}>Priority</TableHeaderCell>
            <TableHeaderCell>Purpose</TableHeaderCell>
            <TableHeaderCell className={styles.copy}>
              <span className={styles.srOnly}>Copy</span>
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
                <TableCell>{purposeLabel(record.purpose)}</TableCell>
                <TableCell>
                  <Button
                    appearance="subtle"
                    size="small"
                    icon={isCopied ? <Checkmark16Regular /> : <Copy16Regular />}
                    aria-label={isCopied ? `Copied value of ${target}` : `Copy value of ${target}`}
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
              Set up SES identity
            </Button>
          </MessageBarActions>
        )}
      </MessageBar>
      {provision.data?.dnsPending && (
        <MessageBar intent="warning">
          <MessageBarBody>SES still has no DKIM records for this domain. Try again in a minute.</MessageBarBody>
        </MessageBar>
      )}
      {provision.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(provision.error)}</MessageBarBody>
        </MessageBar>
      )}
    </div>
  )
}
