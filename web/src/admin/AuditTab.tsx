import { Body1, Spinner, TableBody, TableCell, TableHeader, TableHeaderCell, TableRow } from '@fluentui/react-components'
import { ErrorState } from '../mail/ErrorState'
import { useAudit } from './directoryQueries'
import { formatAuditTime, plainText } from './format'
import { LoadMore } from './LoadMore'
import { useTabStyles } from './tabStyles'
import type { AuditEntry } from './types'
import { useI18n } from '../i18n/useI18n'
import { WideTable } from './WideTable'
import { History48Regular } from '@fluentui/react-icons'
import { EmptyState } from '../ui/EmptyState'

const SHORT_ID = 6

/**
 * Who made a change. A domain admin sees "Platform" for changes by a super
 * admin of another domain or by the operator; those, and an actor with no
 * email, are set apart from real addresses.
 */
function Actor({ entry, mutedClass }: { readonly entry: AuditEntry; readonly mutedClass: string }) {
  const { t } = useI18n()
  if (entry.actorEmail) {
    return <>{plainText(entry.actorEmail)}</>
  }
  const label = entry.byPlatform ? t.admin.audit.platform : t.admin.audit.unknown(plainText((entry.actorId ?? '').slice(-SHORT_ID)))
  return <em className={mutedClass}>{label}</em>
}

export function AuditTab({ domain }: { readonly domain: string }) {
  const { t, locale } = useI18n()
  const styles = useTabStyles()
  const audit = useAudit(domain)
  const rows = audit.data?.pages.flatMap((page) => page.items) ?? []

  return (
    <div className={styles.stack}>
      <Body1 className={styles.hint}>{t.admin.audit.hint}</Body1>
      {audit.isPending && <Spinner label={t.admin.audit.loading} />}
      {audit.isError && <ErrorState error={audit.error} onRetry={() => void audit.refetch()} />}
      {audit.isSuccess && rows.length === 0 && <EmptyState icon={<History48Regular />}>{t.admin.audit.none}</EmptyState>}
      {rows.length > 0 && (
        <WideTable aria-label={t.admin.audit.table} size="small">
          <TableHeader>
            <TableRow>
              <TableHeaderCell>{t.admin.audit.when}</TableHeaderCell>
              <TableHeaderCell>{t.admin.audit.who}</TableHeaderCell>
              <TableHeaderCell>{t.admin.audit.action}</TableHeaderCell>
              <TableHeaderCell>{t.admin.audit.target}</TableHeaderCell>
              <TableHeaderCell>{t.admin.audit.details}</TableHeaderCell>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((entry) => (
              // The time has nanoseconds, so with the action and target it names one entry.
              <TableRow key={`${entry.at}|${entry.action}|${entry.target}`}>
                <TableCell data-label={t.admin.audit.when}>{formatAuditTime(entry.at, locale)}</TableCell>
                <TableCell className={styles.wrap} data-label={t.admin.audit.who}>
                  <Actor entry={entry} mutedClass={styles.muted} />
                </TableCell>
                <TableCell data-label={t.admin.audit.action}>{plainText(entry.action)}</TableCell>
                <TableCell className={styles.wrap} data-label={t.admin.audit.target} data-wide>
                  {plainText(entry.target)}
                </TableCell>
                <TableCell className={styles.wrap} data-label={t.admin.audit.details} data-wide>
                  {plainText(entry.detail?.join(', ') ?? '')}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </WideTable>
      )}
      <LoadMore hasMore={audit.hasNextPage} isLoading={audit.isFetchingNextPage} onLoad={() => void audit.fetchNextPage()} />
    </div>
  )
}
