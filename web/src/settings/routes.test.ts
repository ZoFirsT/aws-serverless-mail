import { describe, expect, it } from 'vitest'
import { formatSettingsRoute, isSettingsPath, parseSettingsSection } from './routes'

describe('settings routes', () => {
  it('knows its own paths', () => {
    expect(isSettingsPath('/settings')).toBe(true)
    expect(isSettingsPath('/settings/security')).toBe(true)
    expect(isSettingsPath('/settingsx')).toBe(false)
    expect(isSettingsPath('/mail/inbox')).toBe(false)
  })

  it('names a section, or none for the list and for anything unknown', () => {
    expect(parseSettingsSection('/settings/vacation')).toBe('vacation')
    expect(parseSettingsSection('/settings')).toBeUndefined()
    expect(parseSettingsSection('/settings/nothing-here')).toBeUndefined()
  })

  it('writes the path of a section and of the list', () => {
    expect(formatSettingsRoute('forwarding')).toBe('/settings/forwarding')
    expect(formatSettingsRoute()).toBe('/settings')
  })
})
