/**
 * The raw values of the design system (docs/design-system.md): the one place
 * a color, a radius or a fixed size is written down. Components read the
 * Fluent theme built from these (design/theme.ts); only the few surfaces that
 * look the same in light and dark, such as the top bar, read them directly.
 */

/** Cool neutrals, from paper to ink. */
export const neutral = {
  0: '#ffffff',
  50: '#fcfcfd',
  100: '#f9f9fa',
  150: '#f6f6f9',
  200: '#f3f3f7',
  250: '#ebebf0',
  300: '#dedee3',
  350: '#c6c6cd',
  400: '#b4b4bb',
  450: '#a4a4ad',
  500: '#8c8c94',
  550: '#72747e',
  600: '#656871',
  650: '#424650',
  700: '#333843',
  750: '#232b37',
  800: '#1b232d',
  850: '#161d26',
  900: '#131920',
  950: '#0f141a',
  1000: '#06080a',
} as const

/** Links, selection and focus. */
export const blue = {
  50: '#f0fbff',
  100: '#d1f1ff',
  200: '#b8e7ff',
  300: '#75cfff',
  400: '#42b4ff',
  600: '#006ce0',
  700: '#004a9e',
  900: '#002b66',
  1000: '#001129',
} as const

/** The one warm color: the action a screen is for, and the brand mark. */
export const orange = {
  100: '#fff3e0',
  400: '#ffb347',
  500: '#ff9900',
  600: '#fa8900',
  700: '#e47911',
} as const

export const status = {
  light: {
    success: '#00802f',
    successSurface: '#effff1',
    danger: '#db0000',
    dangerSurface: '#fff5f5',
    warning: '#855900',
    warningSurface: '#fffef0',
  },
  dark: {
    success: '#2bb534',
    successSurface: '#001401',
    danger: '#ff7a7a',
    dangerSurface: '#1f0000',
    warning: '#fbd332',
    warningSurface: '#191100',
  },
} as const

/**
 * Open Sans with Noto Sans Thai: the two share their proportions, so Thai and
 * Latin sit on one line without a change of rhythm. Both are served by the
 * app itself (main.tsx), so the system fonts after them are only a fallback.
 */
export const fontFamily = {
  base: "'Open Sans Variable', 'Noto Sans Thai Variable', 'Helvetica Neue', Roboto, Arial, 'Noto Sans Thai', sans-serif",
  mono: "Monaco, Menlo, Consolas, 'Courier Prime', Courier, 'Courier New', monospace",
} as const

export const radius = {
  /** Badges, checkboxes, focus rings. */
  small: '4px',
  /** Inputs, menus, list rows, dialogs. */
  medium: '8px',
  /** Notices. */
  large: '12px',
  /** Surfaces that hold a page's content. */
  surface: '16px',
  /** Buttons. */
  pill: '20px',
} as const

export const shadow = {
  light: {
    surface: '0 0 0 1px #e9ebed, 0 1px 8px 2px rgba(0, 7, 22, 0.08)',
    raised: '0 4px 20px 1px rgba(0, 7, 22, 0.10)',
    overlay: '0 8px 36px 2px rgba(0, 7, 22, 0.16)',
  },
  dark: {
    surface: '0 0 0 1px #232b37, 0 1px 8px 2px rgba(0, 4, 12, 0.6)',
    raised: '0 4px 20px 1px rgba(0, 4, 12, 0.9)',
    overlay: '0 8px 36px 2px rgba(0, 4, 12, 0.9)',
  },
} as const

/** Fixed sizes of the app's frame. */
export const size = {
  topBar: '48px',
  folderNav: '248px',
  listPane: '400px',
  /** The width past which a line of text is hard to read. */
  readable: '720px',
  /** A form that stands alone on a page, such as sign-in. */
  formCard: '400px',
  /** A row of the message list, in px: the list is virtual and must know it. */
  messageRow: 76,
} as const

/** The top bar is ink in light and dark alike, like the bar of a console. */
export const topBar = {
  background: neutral[850],
  border: neutral[750],
  foreground: neutral[300],
  foregroundStrong: neutral[0],
  hover: 'rgba(255, 255, 255, 0.10)',
  pressed: 'rgba(255, 255, 255, 0.16)',
  focus: blue[400],
} as const

export const motion = {
  fast: '90ms',
  normal: '135ms',
  slow: '180ms',
  ease: 'cubic-bezier(0, 0, 0, 1)',
} as const
