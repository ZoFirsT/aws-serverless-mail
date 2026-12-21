import {
  Body1,
  Button,
  Link,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Spinner,
  Tab,
  TabList,
  Title3,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { useEffect } from 'react'
import { handleInAppClick } from '../links'
import { ErrorState } from '../mail/ErrorState'
import { navigateTo } from '../navigation'
import { AliasesTab } from './AliasesTab'
import { AuditTab } from './AuditTab'
import { DnsRecords } from './DnsRecords'
import { DomainOverview } from './DomainOverview'
import { domainStatusLabel } from './labels'
import { useDomain } from './queries'
import { type AdminTab, formatAdminRoute, parseTab } from './routes'
import type { DomainDetail as Detail, Viewer } from './types'
import { UsersTab } from './UsersTab'
import { useI18n } from '../i18n/useI18n'
import { StatusIndicator } from '../ui/StatusIndicator'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  name: { minWidth: 0, overflowWrap: 'anywhere' },
  // Five tabs are wider than a phone: they scroll in their own row. Scrolling, it could also shrink to nothing.
  tabs: {
    flexShrink: 0,
    overflowX: 'auto',
    padding: `0 ${tokens.spacingHorizontalXL}`,
    [NARROW_MEDIA]: { padding: `0 ${tokens.spacingHorizontalS}` },
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  body: { padding: `${tokens.spacingVerticalXL} ${tokens.spacingHorizontalXXL}`, [NARROW_MEDIA]: { padding: tokens.spacingHorizontalL } },
  stale: { marginBottom: tokens.spacingVerticalM },
})

const PANEL_ID = 'admin-tab-panel'
const tabId = (tab: AdminTab) => `admin-tab-${tab}`

interface DomainDetailProps {
  readonly name: string
  readonly tab: AdminTab
  readonly viewer: Viewer
}

const TAB_LABELS: readonly { readonly tab: AdminTab }[] = [
  { tab: 'overview' },
  { tab: 'dns' },
  { tab: 'users' },
  { tab: 'aliases' },
  { tab: 'audit' },
]

/**
 * An alias domain has no mailboxes or aliases of its own (the API refuses
 * them): its Users and Aliases tabs point to the domain it is an alias of.
 */
function AliasDomainDirectory({ domain, target, tab }: { readonly domain: string; readonly target: string; readonly tab: AdminTab }) {
  const { t } = useI18n()
  const href = formatAdminRoute({ domain: target, tab })
  return (
    <Body1>
      {t.admin.aliasDomainDirectory(domain, target)}{' '}
      <Link href={href} onClick={(event) => handleInAppClick(event, () => navigateTo(href))}>
        {target}
      </Link>
      .
    </Body1>
  )
}

function TabContent({ tab, detail, viewer }: { readonly tab: AdminTab; readonly detail: Detail; readonly viewer: Viewer }) {
  const target = detail.domain.aliasOf
  if (target && (tab === 'users' || tab === 'aliases')) {
    return <AliasDomainDirectory domain={detail.domain.name} target={target} tab={tab} />
  }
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

function DomainTabs({ name, tab }: { readonly name: string; readonly tab: AdminTab }) {
  const { t } = useI18n()
  const styles = useStyles()
  // A link can open a tab that is past the edge of a phone.
  useEffect(() => {
    document.getElementById(tabId(tab))?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [tab])
  return (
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
        <Tab key={item.tab} value={item.tab} id={tabId(item.tab)} aria-controls={PANEL_ID}>
          {t.admin.tabs[item.tab]}
        </Tab>
      ))}
    </TabList>
  )
}

export function DomainDetail({ name, tab, viewer }: DomainDetailProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const domain = useDomain(name)

  if (domain.isPending) {
    return <Spinner className={styles.body} label={t.admin.loadingDomain} />
  }
  // A failed refresh keeps the page, with a note.
  if (domain.data === undefined) {
    return (
      <div className={styles.body}>
        <ErrorState error={domain.error} onRetry={() => void domain.refetch()} />
      </div>
    )
  }
  const detail = domain.data
  const status = domainStatusLabel(detail.domain, t.admin)
  return (
    <>
      <div className={ui.pageHeader}>
        <Title3 as="h1" className={styles.name}>{detail.domain.name}</Title3>
        <StatusIndicator color={status.color}>
          {status.text}
        </StatusIndicator>
      </div>
      <DomainTabs name={name} tab={tab} />
      <div className={styles.body} role="tabpanel" id={PANEL_ID} aria-labelledby={tabId(tab)} tabIndex={0}>
        {domain.isError && (
          <MessageBar intent="warning" className={styles.stale}>
            <MessageBarBody role="alert">{t.admin.staleDomain}</MessageBarBody>
            <MessageBarActions>
              <Button onClick={() => void domain.refetch()}>{t.common.retry}</Button>
            </MessageBarActions>
          </MessageBar>
        )}
        <TabContent tab={tab} detail={detail} viewer={viewer} />
      </div>
    </>
  )
}
