import { Body1, Spinner, Table, TableBody, TableCell, TableHeader, TableHeaderCell, TableRow } from '@fluentui/react-components'
import { ErrorState } from '../mail/ErrorState'
import { useAudit } from './directoryQueries'
import { formatAuditTime, plainText } from './format'
import { LoadMore } from './LoadMore'
import { useTabStyles } from './tabStyles'
import type { AuditEntry } from './types'

const SHORT_ID = 6

/**
 * Who made a change. A domain admin sees "Platform" for changes by a super
 * admin of another domain or by the operator; those, and an actor with no
 * email, are set apart from real addresses.
 */
function Actor({ entry, mutedClass }: { readonly entry: AuditEntry; readonly mutedClass: string }) {
  if (entry.actorEmail) {
    return <>{plainText(entry.actorEmail)}</>
  }
  const label = entry.byPlatform ? 'Platform' : `Unknown (…${plainText((entry.actorId ?? '').slice(-SHORT_ID))})`
  return <em className={mutedClass}>{label}</em>
}

export function AuditTab({ domain }: { readonly domain: string }) {
  const styles = useTabStyles()
  const audit = useAudit(domain)
  const rows = audit.data?.pages.flatMap((page) => page.items) ?? []

  return (
    <div className={styles.stack}>
      <Body1 className={styles.hint}>Every change to the domain, newest first. Entries are kept for a year.</Body1>
      {audit.isPending && <Spinner label="Loading the audit log" />}
      {audit.isError && <ErrorState error={audit.error} onRetry={() => void audit.refetch()} />}
      {audit.isSuccess && rows.length === 0 && <Body1 className={styles.muted}>No changes yet.</Body1>}
      {rows.length > 0 && (
        <Table aria-label="Audit log" size="small">
          <TableHeader>
            <TableRow>
              <TableHeaderCell>When</TableHeaderCell>
              <TableHeaderCell>Who</TableHeaderCell>
              <TableHeaderCell>Action</TableHeaderCell>
              <TableHeaderCell>Target</TableHeaderCell>
              <TableHeaderCell>Details</TableHeaderCell>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((entry) => (
              // The time has nanoseconds, so with the action and target it names one entry.
              <TableRow key={`${entry.at}|${entry.action}|${entry.target}`}>
                <TableCell>{formatAuditTime(entry.at)}</TableCell>
                <TableCell className={styles.wrap}>
                  <Actor entry={entry} mutedClass={styles.muted} />
                </TableCell>
                <TableCell>{plainText(entry.action)}</TableCell>
                <TableCell className={styles.wrap}>{plainText(entry.target)}</TableCell>
                <TableCell className={styles.wrap}>{plainText(entry.detail?.join(', ') ?? '')}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <LoadMore hasMore={audit.hasNextPage} isLoading={audit.isFetchingNextPage} onLoad={() => void audit.fetchNextPage()} />
    </div>
  )
}
