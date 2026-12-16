import { createContext, useContext } from 'react'
import { type Language, MESSAGES, type Messages } from './messages'

/** Kept in this browser, as the colour scheme is. */
export const LANGUAGE_KEY = 'aws-serverless-mail.language'
const LANGUAGES: readonly Language[] = ['en', 'th']
/** Dates in Thai use the Buddhist era, as Thai readers expect. */
export const LOCALES: Readonly<Record<Language, string>> = { en: 'en-GB', th: 'th-TH' }

function browserLanguage(): Language {
  const preferred = navigator.languages?.[0] ?? navigator.language ?? ''
  return preferred.toLowerCase().startsWith('th') ? 'th' : 'en'
}

export function storedLanguage(): Language {
  try {
    const value = localStorage.getItem(LANGUAGE_KEY)
    return LANGUAGES.find((l) => l === value) ?? browserLanguage()
  } catch {
    return browserLanguage()
  }
}

export interface I18n {
  readonly t: Messages
  readonly lang: Language
  /** For dates and numbers. */
  readonly locale: string
  readonly setLang: (next: Language) => void
}

export const I18nContext = createContext<I18n | undefined>(undefined)

const ENGLISH: I18n = { t: MESSAGES.en, lang: 'en', locale: LOCALES.en, setLang: () => undefined }

/** The words of the chosen language; English outside a provider, as in a component's own test. */
export function useI18n(): I18n {
  return useContext(I18nContext) ?? ENGLISH
}

/** A system folder's name in the chosen language; a folder the user made, or a role this app does not know, keeps its own. */
export function folderLabel(t: Messages, folder: { readonly name: string; readonly role?: string }): string {
  const roles: Readonly<Record<string, string>> = t.folders.roles
  return folder.role && Object.hasOwn(roles, folder.role) ? roles[folder.role]! : folder.name
}
