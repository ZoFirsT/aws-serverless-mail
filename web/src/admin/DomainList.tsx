import {
  Badge,
  Body1,
  Button,
  Link,
  Spinner,
  Subtitle1,
  Table,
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
import { statusLabel, typeLabel } from './labels'
import { useDomains } from './queries'
import { formatAdminRoute, isHostname } from './routes'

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
  const styles = useStyles()
  const domains = useDomains()
  const [adding, setAdding] = useState(false)

  return (
    <>
      <div className={styles.header}>
        <Subtitle1 as="h1" className={styles.title}>
          Domains
        </Subtitle1>
        {isSuperAdmin && (
          <Button appearance="primary" icon={<Add20Regular />} onClick={() => setAdding(true)}>
            Add domain
          </Button>
        )}
      </div>
      <div className={styles.body}>
        {domains.isPending && <Spinner label="Loading domains" />}
        {domains.isError && <ErrorState error={domains.error} onRetry={() => void domains.refetch()} />}
        {domains.data?.length === 0 && <Body1 className={styles.muted}>No domains yet.</Body1>}
        {domains.data && domains.data.length > 0 && (
          <Table aria-label="Domains">
            <TableHeader>
              <TableRow>
                <TableHeaderCell>Domain</TableHeaderCell>
                <TableHeaderCell>Status</TableHeaderCell>
                <TableHeaderCell>Type</TableHeaderCell>
                <TableHeaderCell>Catch-all</TableHeaderCell>
              </TableRow>
            </TableHeader>
            <TableBody>
              {domains.data.map((domain) => {
                const status = statusLabel(domain.status)
                const href = formatAdminRoute({ domain: domain.name, tab: 'overview' })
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
                    <TableCell>{typeLabel(domain)}</TableCell>
                    <TableCell>{domain.catchAll ?? <span className={styles.muted}>None</span>}</TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        )}
      </div>
      {adding && <AddDomainDialog onClose={() => setAdding(false)} />}
    </>
  )
}
