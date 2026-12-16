import { type Theme, webDarkTheme, webLightTheme } from '@fluentui/react-components'

/** Fluent's stack, with a Thai fallback so Thai text does not change font mid-line. */
const FONT_FAMILY =
  "'Segoe UI', 'Segoe UI Web (West European)', -apple-system, BlinkMacSystemFont, Roboto, 'Helvetica Neue', 'Noto Sans Thai', sans-serif"

export const appTheme: Theme = { ...webLightTheme, fontFamilyBase: FONT_FAMILY }
/** The same app in dark mode (#23). */
export const appDarkTheme: Theme = { ...webDarkTheme, fontFamilyBase: FONT_FAMILY }
/** The portal-style top bar is dark in a light app. */
export const headerTheme: Theme = { ...webDarkTheme, fontFamilyBase: FONT_FAMILY }
