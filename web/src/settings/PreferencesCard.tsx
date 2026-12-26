import { Field, Radio, RadioGroup, Switch } from '@fluentui/react-components'
import type { Language } from '../i18n/messages'
import { useI18n } from '../i18n/useI18n'
import { type ColorScheme, useColorSchemeChoice } from '../shell/useColorScheme'
import { setShortcutsEnabled, useShortcutsEnabled } from '../shell/useShortcutsEnabled'
import { LANGUAGE_NAMES, SCHEMES, SCHEME_WORDS } from './preferences'
import { SettingsCard } from './SettingsCard'

/** How this browser shows the app. Each takes effect at once, so there is nothing to save. */
export function PreferencesCard() {
  const { t, lang, setLang } = useI18n()
  const scheme = useColorSchemeChoice()
  const shortcutsOn = useShortcutsEnabled()
  const pickScheme = (value: string) => {
    const next: ColorScheme | undefined = SCHEMES.find((one) => one === value)
    if (next) {
      scheme?.setPreference(next)
    }
  }
  const pickLanguage = (value: string) => {
    const next: Language | undefined = LANGUAGE_NAMES.find(([one]) => one === value)?.[0]
    if (next) {
      setLang(next)
    }
  }

  return (
    <SettingsCard label={t.settings.sections.preferences} description={t.settings.thisBrowser}>
      {scheme && (
        <Field label={t.shell.appearance}>
          <RadioGroup layout="horizontal" value={scheme.preference} onChange={(_, data) => pickScheme(data.value)}>
            {SCHEMES.map((value) => (
              <Radio key={value} value={value} label={t.shell[SCHEME_WORDS[value]]} />
            ))}
          </RadioGroup>
        </Field>
      )}
      <Field label={t.shell.language}>
        <RadioGroup layout="horizontal" value={lang} onChange={(_, data) => pickLanguage(data.value)}>
          {LANGUAGE_NAMES.map(([value, name]) => (
            <Radio key={value} value={value} label={<span lang={value}>{name}</span>} />
          ))}
        </RadioGroup>
      </Field>
      <Field hint={t.settings.shortcutsHint}>
        <Switch label={t.shell.keyboardShortcuts} checked={shortcutsOn} onChange={(_, data) => setShortcutsEnabled(data.checked)} />
      </Field>
    </SettingsCard>
  )
}
