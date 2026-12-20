import {
  Badge,
  Body1,
  Button,
  Link,
  Spinner,
  Subtitle1,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Add20Regular } from '@fluentui/react-icons'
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

/** A domain being set up opens at its DNS records: they are what it waits for. */
const SETTING_UP: readonly DomainStatus[] = ['PENDING_DNS', 'VERIFYING', 'FAILED']

const useStyles = makeStyles({
  header: {
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalM,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL}`,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  title: { flexGrow: 1 },
  body: { padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalL}` },
  muted: { color: tokens.colorNeutralForeground3 },
})

interface DomainListProps {
  readonly isSuperAdmin: boolean
}

export function DomainList({ isSuperAdmin }: DomainListProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const domains = useDomains()
  const [adding, setAdding] = useState(false)

  return (
    <>
      <div className={styles.header}>
        <Subtitle1 as="h1" className={styles.title}>
          {t.admin.domains}
        </Subtitle1>
        {isSuperAdmin && (
          <Button appearance="primary" icon={<Add20Regular />} onClick={() => setAdding(true)}>
            {t.admin.addDomain}
          </Button>
        )}
      </div>
      <div className={styles.body}>
        {domains.isPending && <Spinner label={t.admin.loadingDomains} />}
        {domains.isError && <ErrorState error={domains.error} onRetry={() => void domains.refetch()} />}
        {domains.data?.length === 0 && <Body1 className={styles.muted}>{t.admin.noDomains}</Body1>}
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
                  <TableRow key={domain.name}>
                    <TableCell>
                      {isHostname(domain.name) ? (
                        <Link href={href} onClick={(event) => handleInAppClick(event, () => navigateTo(href))}>
                          {domain.name}
                        </Link>
                      ) : (
                        domain.name
                      )}
                    </TableCell>
                    <TableCell>
                      <Badge appearance="tint" color={status.color}>
                        {status.text}
                      </Badge>
                    </TableCell>
                    <TableCell>{typeLabel(domain, t.admin)}</TableCell>
                    <TableCell>{domain.catchAll ?? <span className={styles.muted}>{t.admin.none}</span>}</TableCell>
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
