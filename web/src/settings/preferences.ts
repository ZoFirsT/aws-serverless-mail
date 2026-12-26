import type { Language } from '../i18n/messages'
import type { ColorScheme } from '../shell/useColorScheme'

export const SCHEMES: readonly ColorScheme[] = ['system', 'light', 'dark']
export const SCHEME_WORDS = { system: 'matchSystem', light: 'light', dark: 'dark' } as const

/** Each language named in itself, so either reader finds theirs. */
export const LANGUAGE_NAMES: readonly (readonly [Language, string])[] = [
  ['th', 'ไทย'],
  ['en', 'English'],
]
