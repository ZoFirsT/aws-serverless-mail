import {
  Button,
  Link,
  Spinner,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { Add20Regular, Globe48Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { handleInAppClick } from '../links'
import { ErrorState } from '../mail/ErrorState'
import { navigateTo } from '../navigation'
import { AddDomainDialog } from './AddDomainDialog'
import { domainStatusLabel, typeLabel } from './labels'
import { useDomains } from './queries'
import { formatAdminRoute, isHostname } from './routes'
import type { DomainStatus } from './types'
import { useI18n } from '../i18n/useI18n'
import { WideTable } from './WideTable'
import { StatusIndicator } from '../ui/StatusIndicator'
import { EmptyState } from '../ui/EmptyState'
import { useUiStyles } from '../ui/styles'

/** A domain being set up opens at its DNS records: they are what it waits for. */
const SETTING_UP: readonly DomainStatus[] = ['PENDING_DNS', 'VERIFYING', 'FAILED']

const useStyles = makeStyles({
  title: { flexGrow: 1 },
  row: { height: '56px' },
  name: { fontSize: tokens.fontSizeBase400, fontWeight: tokens.fontWeightSemibold, overflowWrap: 'anywhere' },
})

interface DomainListProps {
  readonly isSuperAdmin: boolean
}

export function DomainList({ isSuperAdmin }: DomainListProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const domains = useDomains()
  const [adding, setAdding] = useState(false)

  return (
    <>
      <div className={ui.pageHeader}>
        <h1 className={mergeClasses(ui.display, styles.title)}>{t.admin.domains}</h1>
        {isSuperAdmin && (
          <Button appearance="primary" icon={<Add20Regular />} onClick={() => setAdding(true)}>
            {t.admin.addDomain}
          </Button>
        )}
      </div>
      <div className={ui.pageBody}>
        {domains.isPending && <Spinner label={t.admin.loadingDomains} />}
        {domains.isError && <ErrorState error={domains.error} onRetry={() => void domains.refetch()} />}
        {domains.data?.length === 0 && <EmptyState icon={<Globe48Regular />}>{t.admin.noDomains}</EmptyState>}
        {domains.data && domains.data.length > 0 && (
          <WideTable aria-label={t.admin.domains}>
            <TableHeader>
              <TableRow>
                <TableHeaderCell>{t.admin.domain}</TableHeaderCell>
                <TableHeaderCell>{t.admin.status}</TableHeaderCell>
                <TableHeaderCell>{t.admin.type}</TableHeaderCell>
                <TableHeaderCell>{t.admin.catchAll}</TableHeaderCell>
              </TableRow>
            </TableHeader>
            <TableBody>
              {domains.data.map((domain) => {
                const status = domainStatusLabel(domain, t.admin)
                const href = formatAdminRoute({ domain: domain.name, tab: SETTING_UP.includes(domain.status) ? 'dns' : 'overview' })
                return (
                  <TableRow key={domain.name} className={styles.row}>
                    <TableCell>
                      {isHostname(domain.name) ? (
                        <Link className={styles.name} href={href} onClick={(event) => handleInAppClick(event, () => navigateTo(href))}>
                          {domain.name}
                        </Link>
                      ) : (
                        domain.name
                      )}
                    </TableCell>
                    <TableCell>
                      <StatusIndicator color={status.color}>
                        {status.text}
                      </StatusIndicator>
                    </TableCell>
                    <TableCell>{typeLabel(domain, t.admin)}</TableCell>
                    <TableCell>{domain.catchAll ?? <span className={ui.muted}>{t.admin.none}</span>}</TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </WideTable>
        )}
      </div>
      {adding && <AddDomainDialog onClose={() => setAdding(false)} />}
    </>
  )
}
