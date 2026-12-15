import { Badge, Spinner, Tab, TabList, Title3, makeStyles, tokens } from '@fluentui/react-components'
import { ErrorState } from '../mail/ErrorState'
import { navigateTo } from '../navigation'
import { AliasesTab } from './AliasesTab'
import { AuditTab } from './AuditTab'
import { DnsRecords } from './DnsRecords'
import { DomainOverview } from './DomainOverview'
import { statusLabel } from './labels'
import { useDomain } from './queries'
import { type AdminTab, formatAdminRoute, parseTab } from './routes'
import type { DomainDetail as Detail, Viewer } from './types'
import { UsersTab } from './UsersTab'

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

const PANEL_ID = 'admin-tab-panel'

interface DomainDetailProps {
  readonly name: string
  readonly tab: AdminTab
  readonly viewer: Viewer
}

const TAB_LABELS: readonly { readonly tab: AdminTab; readonly label: string }[] = [
  { tab: 'overview', label: 'Overview' },
  { tab: 'dns', label: 'DNS records' },
  { tab: 'users', label: 'Mailboxes' },
  { tab: 'aliases', label: 'Aliases' },
  { tab: 'audit', label: 'Audit log' },
]

function TabContent({ tab, detail, viewer }: { readonly tab: AdminTab; readonly detail: Detail; readonly viewer: Viewer }) {
  switch (tab) {
    case 'overview':
      return <DomainOverview detail={detail} isSuperAdmin={viewer.isSuperAdmin} />
    case 'dns':
      return <DnsRecords detail={detail} isSuperAdmin={viewer.isSuperAdmin} />
    case 'users':
      return <UsersTab domain={detail.domain} viewer={viewer} />
    case 'aliases':
      return <AliasesTab domain={detail.domain} viewer={viewer} />
    case 'audit':
      return <AuditTab domain={detail.domain.name} />
  }
}

export function DomainDetail({ name, tab, viewer }: DomainDetailProps) {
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
        onTabSelect={(_, data) => {
          const next = parseTab(data.value)
          if (next) {
            navigateTo(formatAdminRoute({ domain: name, tab: next }))
          }
        }}
      >
        {TAB_LABELS.map((item) => (
          <Tab key={item.tab} value={item.tab} id={`admin-tab-${item.tab}`} aria-controls={PANEL_ID}>
            {item.label}
          </Tab>
        ))}
      </TabList>
      <div className={styles.body} role="tabpanel" id={PANEL_ID} aria-labelledby={`admin-tab-${tab}`} tabIndex={0}>
        <TabContent tab={tab} detail={detail} viewer={viewer} />
      </div>
    </>
  )
}
