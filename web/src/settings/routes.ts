/** The settings page's sections, in the order its list shows them. */
export const SECTIONS = ['identity', 'vacation', 'forwarding', 'notifications', 'security', 'preferences'] as const

export type SettingsSection = (typeof SECTIONS)[number]

const ROOT = '/settings'

export function isSettingsPath(pathname: string): boolean {
  return pathname === ROOT || pathname.startsWith(`${ROOT}/`)
}

/** The section a path names; none for the list itself and for a path that names nothing. */
export function parseSettingsSection(pathname: string): SettingsSection | undefined {
  const name = pathname.slice(ROOT.length + 1)
  return isSettingsPath(pathname) ? SECTIONS.find((section) => section === name) : undefined
}

export function formatSettingsRoute(section?: SettingsSection): string {
  return section ? `${ROOT}/${section}` : ROOT
}
