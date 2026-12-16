import { type ReactNode, useCallback, useLayoutEffect, useMemo, useState } from 'react'
import { type Language, MESSAGES } from './messages'
import { I18nContext, LANGUAGE_KEY, LOCALES, storedLanguage } from './useI18n'

/** Thai or English (#23): the user's choice, else the browser's language. */
export function I18nProvider({ children }: { readonly children: ReactNode }) {
  const [lang, setStored] = useState<Language>(storedLanguage)
  // Before the first paint, so a screen reader never reads Thai as English.
  useLayoutEffect(() => {
    document.documentElement.lang = lang
  }, [lang])
  const setLang = useCallback((next: Language) => {
    setStored(next)
    try {
      localStorage.setItem(LANGUAGE_KEY, next)
    } catch {
      // The choice lasts until the page is closed.
    }
  }, [])
  const value = useMemo(() => ({ t: MESSAGES[lang], lang, locale: LOCALES[lang], setLang }), [lang, setLang])
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

