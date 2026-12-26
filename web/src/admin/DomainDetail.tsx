import {
  Body1,
  Button,
  Link,
  MessageBar,
  MessageBarActions,
  Menu,
  MenuItemRadio,
  MenuList,
  MenuPopover,
  MenuTrigger,
  MessageBarBody,
  Spinner,
  Tab,
  TabList,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { ChevronDown20Regular } from '@fluentui/react-icons'
import { handleInAppClick } from '../links'
import { ErrorState } from '../mail/ErrorState'
import { navigateTo } from '../navigation'
import { AliasesTab } from './AliasesTab'
import { AuditTab } from './AuditTab'
import { DnsRecords } from './DnsRecords'
import { DomainOverview } from './DomainOverview'
import { DomainSettings } from './DomainSettings'
import { domainStatusLabel } from './labels'
import { useDomain, useDomains } from './queries'
import { type AdminTab, formatAdminRoute, isHostname, parseTab } from './routes'
import type { DomainDetail as Detail, Viewer } from './types'
import { UsersTab } from './UsersTab'
import { useI18n } from '../i18n/useI18n'
import { StatusIndicator } from '../ui/StatusIndicator'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  title: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalXS, minWidth: 0 },
  name: { minWidth: 0, overflowWrap: 'anywhere' },
  // Six tabs are wider than a phone: they go on to a second line, where a row
  // that scrolls would hide the last of them with nothing to say they are there.
  tabs: { flexWrap: 'wrap', borderBottom: `1px solid ${tokens.colorNeutralStroke2}` },
  // The bar under the chosen tab slides from the last one, sideways only. Across two
  // lines Safari keeps the stretched bar as something to scroll to, so no slide there.
  tab: { [NARROW_MEDIA]: { '&[aria-selected="true"]::after': { transform: 'none', transitionProperty: 'none' } } },
  body: { paddingTop: tokens.spacingVerticalXXL, [NARROW_MEDIA]: { paddingTop: tokens.spacingVerticalL } },
  stale: { marginBottom: tokens.spacingVerticalM },
})

const PANEL_ID = 'admin-tab-panel'
const tabId = (tab: AdminTab) => `admin-tab-${tab}`

interface DomainDetailProps {
  readonly name: string
  readonly tab: AdminTab
  readonly viewer: Viewer
}

/** In the order of the everyday work: the people first, the plumbing after. */
const TAB_ORDER: readonly AdminTab[] = ['overview', 'users', 'aliases', 'dns', 'settings', 'audit']

/** A domain admin has nothing to set on an alias domain. */
function hasSettings(detail: Detail, viewer: Viewer): boolean {
  return viewer.isSuperAdmin || !detail.domain.aliasOf
}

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
    case 'settings':
      return hasSettings(detail, viewer) ? (
        <DomainSettings detail={detail} isSuperAdmin={viewer.isSuperAdmin} />
      ) : (
        <DomainOverview detail={detail} isSuperAdmin={viewer.isSuperAdmin} />
      )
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

function DomainTabs({ name, tab, settings }: { readonly name: string; readonly tab: AdminTab; readonly settings: boolean }) {
  const { t } = useI18n()
  const styles = useStyles()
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
      {TAB_ORDER.filter((item) => settings || item !== 'settings').map((item) => (
        <Tab key={item} value={item} id={tabId(item)} aria-controls={PANEL_ID} className={styles.tab}>
          {t.admin.tabs[item]}
        </Tab>
      ))}
    </TabList>
  )
}

/** To the same page of another domain, without going back to the list. */
function DomainSwitcher({ name, tab }: { readonly name: string; readonly tab: AdminTab }) {
  const { t } = useI18n()
  const domains = useDomains()
  const names = domains.data?.map((domain) => domain.name).filter(isHostname) ?? []
  if (names.length < 2) {
    return null
  }
  return (
    <Menu
      checkedValues={{ domain: [name] }}
      onCheckedValueChange={(_, data) => {
        const next = data.checkedItems[0]
        if (next && next !== name) {
          navigateTo(formatAdminRoute({ domain: next, tab }))
        }
      }}
    >
      <MenuTrigger disableButtonEnhancement>
        <Button appearance="subtle" icon={<ChevronDown20Regular />} aria-label={t.admin.switchDomain} title={t.admin.switchDomain} />
      </MenuTrigger>
      <MenuPopover>
        <MenuList>
          {names.map((one) => (
            <MenuItemRadio key={one} name="domain" value={one}>
              {one}
            </MenuItemRadio>
          ))}
        </MenuList>
      </MenuPopover>
    </Menu>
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
  // Switching domain can land on a tab this one does not have for this admin.
  const settings = hasSettings(detail, viewer)
  const shown = tab === 'settings' && !settings ? 'overview' : tab
  return (
    <>
      <div className={ui.pageHeader}>
        {/* Kept together: a long name wraps beside the switcher, which otherwise drops below on its own. */}
        <div className={styles.title}>
          <h1 className={mergeClasses(ui.display, styles.name)}>{detail.domain.name}</h1>
          <DomainSwitcher name={detail.domain.name} tab={tab} />
        </div>
        <StatusIndicator color={status.color}>
          {status.text}
        </StatusIndicator>
      </div>
      <DomainTabs name={name} tab={shown} settings={settings} />
      <div className={styles.body} role="tabpanel" id={PANEL_ID} aria-labelledby={tabId(shown)} tabIndex={0}>
        {domain.isError && (
          <MessageBar intent="warning" className={styles.stale}>
            <MessageBarBody role="alert">{t.admin.staleDomain}</MessageBarBody>
            <MessageBarActions>
              <Button onClick={() => void domain.refetch()}>{t.common.retry}</Button>
            </MessageBarActions>
          </MessageBar>
        )}
        <TabContent tab={shown} detail={detail} viewer={viewer} />
      </div>
    </>
  )
}
