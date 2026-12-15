import { Body1, Spinner, Table, TableBody, TableCell, TableHeader, TableHeaderCell, TableRow } from '@fluentui/react-components'
import { ErrorState } from '../mail/ErrorState'
import { useAudit } from './directoryQueries'
import { formatAuditTime } from './format'
import { LoadMore } from './LoadMore'
import { useTabStyles } from './tabStyles'
import type { AuditEntry } from './types'

/** A domain admin sees "Platform" for changes made by a super admin of another domain or by the operator. */
function actorOf(entry: AuditEntry): string {
  if (entry.actorEmail) {
    return entry.actorEmail
  }
  return entry.byPlatform ? 'Platform' : (entry.actorId ?? 'Unknown')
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
            {rows.map((entry, index) => (
              // Two entries can share a time and target; the position within the log is stable.
              <TableRow key={`${entry.at}-${index}`}>
                <TableCell>{formatAuditTime(entry.at)}</TableCell>
                <TableCell className={styles.wrap}>{actorOf(entry)}</TableCell>
                <TableCell>{entry.action}</TableCell>
                <TableCell className={styles.wrap}>{entry.target}</TableCell>
                <TableCell className={styles.wrap}>{entry.detail?.join(', ') ?? ''}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <LoadMore hasMore={audit.hasNextPage} isLoading={audit.isFetchingNextPage} onLoad={() => void audit.fetchNextPage()} />
    </div>
  )
}
