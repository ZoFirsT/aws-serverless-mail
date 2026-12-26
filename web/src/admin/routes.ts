/** Where the admin is: the list of domains, or one domain's tab. */
export type AdminTab = 'overview' | 'users' | 'aliases' | 'dns' | 'settings' | 'audit'

export interface AdminRoute {
  readonly domain?: string
  readonly tab: AdminTab
}

const ADMIN_ROOT = '/admin'
const DOMAINS_PREFIX = `${ADMIN_ROOT}/domains/`
const TABS: readonly AdminTab[] = ['overview', 'users', 'aliases', 'dns', 'settings', 'audit']
/** Lowercase host names only, as the API stores them: no escapes, no dot segments. */
const HOSTNAME = /^(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9-]{2,63}$/

export function isHostname(name: string): boolean {
  return HOSTNAME.test(name)
}

export function parseTab(value: unknown): AdminTab | undefined {
  return TABS.find((t) => t === value)
}

export function isAdminPath(pathname: string): boolean {
  return pathname === ADMIN_ROOT || pathname.startsWith(`${ADMIN_ROOT}/`)
}

export function parseAdminRoute(pathname: string): AdminRoute {
  if (!pathname.startsWith(DOMAINS_PREFIX)) {
    return { tab: 'overview' }
  }
  const [domain, tab] = pathname.slice(DOMAINS_PREFIX.length).split('/')
  if (!domain || !HOSTNAME.test(domain)) {
    return { tab: 'overview' }
  }
  return { domain, tab: parseTab(tab) ?? 'overview' }
}

export function formatAdminRoute(route: AdminRoute): string {
  if (route.domain === undefined) {
    return ADMIN_ROOT
  }
  const domain = `${DOMAINS_PREFIX}${route.domain}`
  return route.tab === 'overview' ? domain : `${domain}/${route.tab}`
}

/** The mailbox and alias names the API accepts: lowercase letters and digits, joined by single . _ + or -. */
const LOCAL_PART = /^[a-z0-9]+([._+-][a-z0-9]+)*$/
const MAX_LOCAL_PART = 64

export function isLocalPart(local: string): boolean {
  return local.length <= MAX_LOCAL_PART && LOCAL_PART.test(local)
}
