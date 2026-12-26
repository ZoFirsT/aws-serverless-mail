import { useForwarding, useIdentities, useNotifications, useVacation } from '../api/queries'
import type { AuthService } from '../auth/types'
import { useI18n } from '../i18n/useI18n'
import { useColorSchemeChoice } from '../shell/useColorScheme'
import { useTotpEnabled } from '../shell/useTotpEnabled'
import { LANGUAGE_NAMES, SCHEME_WORDS } from './preferences'
import type { SettingsSection } from './routes'

/** What each section is set to now, so the list answers most questions without being opened. */
export interface SectionStatus {
  readonly text: string
  /** Something the reader should look at. */
  readonly attention?: boolean
}

export type SettingStatuses = Readonly<Partial<Record<SettingsSection, SectionStatus>>>

/** A section says nothing until its setting has loaded: a guess would be worse than a gap. */
export function useSettingStatuses(auth: AuthService): SettingStatuses {
  const { t, lang } = useI18n()
  const scheme = useColorSchemeChoice()
  const identities = useIdentities()
  const vacation = useVacation()
  const forwarding = useForwarding()
  const notifications = useNotifications()
  const twoStep = useTotpEnabled(auth)
  const words = t.settings.status

  const name = identities.data?.[0]?.name
  const to = forwarding.data
  const devices = notifications.data?.devices.length
  const language = LANGUAGE_NAMES.find(([value]) => value === lang)?.[1] ?? lang
  return {
    identity: identities.data && { text: name || words.noName },
    vacation: vacation.data && { text: vacation.data.enabled ? words.on : words.off },
    forwarding: to && { text: to.verified && to.address ? to.address : to.pending ? words.waitingForCode : words.off },
    notifications: devices === undefined ? undefined : { text: devices ? words.devices(devices) : words.off },
    security: twoStep.data === undefined ? undefined : { text: twoStep.data ? words.twoStepOn : words.twoStepOff, attention: !twoStep.data },
    preferences: { text: scheme ? `${language} · ${t.shell[SCHEME_WORDS[scheme.preference]]}` : language },
  }
}
