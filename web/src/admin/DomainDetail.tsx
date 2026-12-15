import { Badge, Spinner, Tab, TabList, Title3, makeStyles, tokens } from '@fluentui/react-components'
import { ErrorState } from '../mail/ErrorState'
import { navigateTo } from '../navigation'
import { DnsRecords } from './DnsRecords'
import { DomainOverview } from './DomainOverview'
import { statusLabel } from './labels'
import { useDomain } from './queries'
import { type AdminTab, formatAdminRoute } from './routes'

const useStyles = makeStyles({
  header: {
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalM,
    padding: `${tokens.spacingVerticalL} ${tokens.spacingHorizontalL} ${tokens.spacingVerticalS}`,
  },
  tabs: { padding: `0 ${tokens.spacingHorizontalS}`, borderBottom: `1px solid ${tokens.colorNeutralStroke2}` },
  body: { padding: tokens.spacingHorizontalL },
})

interface DomainDetailProps {
  readonly name: string
  readonly tab: AdminTab
  readonly isSuperAdmin: boolean
}

export function DomainDetail({ name, tab, isSuperAdmin }: DomainDetailProps) {
  const styles = useStyles()
  const domain = useDomain(name)

  if (domain.isPending) {
    return <Spinner className={styles.body} label="Loading the domain" />
  }
  if (domain.isError) {
    return (
      <div className={styles.body}>
        <ErrorState error={domain.error} onRetry={() => void domain.refetch()} />
      </div>
    )
  }
  const detail = domain.data
  const status = statusLabel(detail.domain.status)
  return (
    <>
      <div className={styles.header}>
        <Title3 as="h1">{detail.domain.name}</Title3>
        <Badge appearance="tint" color={status.color}>
          {status.text}
        </Badge>
      </div>
      <TabList
        className={styles.tabs}
        selectedValue={tab}
        onTabSelect={(_, data) => navigateTo(formatAdminRoute({ domain: name, tab: data.value as AdminTab }))}
      >
        <Tab value="overview">Overview</Tab>
        <Tab value="dns">DNS records</Tab>
      </TabList>
      <div className={styles.body} role="tabpanel">
        {tab === 'overview' ? (
          <DomainOverview detail={detail} isSuperAdmin={isSuperAdmin} />
        ) : (
          <DnsRecords detail={detail} isSuperAdmin={isSuperAdmin} />
        )}
      </div>
    </>
  )
}
