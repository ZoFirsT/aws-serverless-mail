import { createContext, useCallback, useContext, useEffect, useState } from 'react'
import { neutral, night } from '../design/tokens'

export type ColorScheme = 'system' | 'light' | 'dark'

/** Where the choice is kept: in this browser, as most webmail keeps it. */
export const COLOR_SCHEME_KEY = 'aws-serverless-mail.colorScheme'
const DARK_QUERY = '(prefers-color-scheme: dark)'
const SCHEMES: readonly ColorScheme[] = ['system', 'light', 'dark']

function storedPreference(): ColorScheme {
  try {
    const value = localStorage.getItem(COLOR_SCHEME_KEY)
    return SCHEMES.find((s) => s === value) ?? 'system'
  } catch {
    return 'system' // storage blocked: follow the system
  }
}

function systemQuery(): MediaQueryList | undefined {
  return typeof window.matchMedia === 'function' ? window.matchMedia(DARK_QUERY) : undefined
}

/**
 * Light or dark (#23): the user's choice, or the system's, which is followed
 * as it changes. The page's color-scheme follows too, for scroll bars and
 * form controls.
 */
export function useColorScheme(): { preference: ColorScheme; setPreference: (next: ColorScheme) => void; dark: boolean } {
  const [preference, setStored] = useState<ColorScheme>(storedPreference)
  const [systemDark, setSystemDark] = useState(() => systemQuery()?.matches ?? false)

  useEffect(() => {
    const query = systemQuery()
    if (!query) {
      return undefined
    }
    const onChange = () => setSystemDark(query.matches)
    query.addEventListener('change', onChange)
    return () => query.removeEventListener('change', onChange)
  }, [])

  const dark = preference === 'dark' || (preference === 'system' && systemDark)
  useEffect(() => {
    document.documentElement.style.colorScheme = dark ? 'dark' : 'light'
    // The browser's own bar matches the app's top bar (index.html).
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', dark ? night.surface : neutral[0])
  }, [dark])

  const setPreference = useCallback((next: ColorScheme) => {
    setStored(next)
    try {
      localStorage.setItem(COLOR_SCHEME_KEY, next)
    } catch {
      // The choice lasts until the page is closed.
    }
  }, [])
  return { preference, setPreference, dark }
}

export interface ColorSchemeChoice {
  readonly preference: ColorScheme
  readonly setPreference: (next: ColorScheme) => void
  /** Whether the page is dark now, whatever the preference says. */
  readonly dark?: boolean
}

/** The choice, for the menu that changes it; App provides it. */
export const ColorSchemeContext = createContext<ColorSchemeChoice | undefined>(undefined)

export function useColorSchemeChoice(): ColorSchemeChoice | undefined {
  return useContext(ColorSchemeContext)
}
