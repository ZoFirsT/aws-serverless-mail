/**
 * The raw values of the design system (docs/design-system.md): the one place
 * a color, a radius or a fixed size is written down. Components read the
 * Fluent theme built from these (design/theme.ts); only the surfaces that look
 * the same in light and dark, such as the folder rail and the gradient mesh,
 * read them directly.
 */

/** The one brand color: the action a screen is for, links, selection, focus. */
export const indigo = {
  press: '#2e2b8c',
  deep: '#4434d4',
  base: '#533afd',
  soft: '#665efd',
  bright: '#958ffd',
  light: '#a9a4ff',
  subdued: '#b9b9f9',
  tintHover: '#e3e1fe',
  tint: '#eeedff',
} as const

/** Deep navy for type and dark surfaces, cool off-whites for the page. */
export const neutral = {
  0: '#ffffff',
  soft: '#f6f9fc',
  sunken: '#eef3f8',
  hairline: '#e3e8ee',
  line: '#cfd8e4',
  disabled: '#a3b1c6',
  field: '#7c8da6',
  mute2: '#61718a',
  mute: '#5b6b84',
  inkSecondary: '#273951',
  ink: '#0d253d',
  navy: '#1c1e54',
} as const

/** The dark theme's own neutrals, all leaning to navy (#23). */
export const night = {
  canvas: '#0b0f26',
  surface: '#121735',
  raised: '#1b2147',
  pressed: '#232a57',
  selected: '#242a63',
  selectedHover: '#2c3377',
  hairline: '#262d57',
  line: '#353d70',
  disabled: '#4f5785',
  field: '#6a73a8',
  fieldHover: '#8b93c4',
  mute2: '#8a91ba',
  mute: '#9aa1c4',
  inkSecondary: '#c3c8e0',
  ink: '#e6e9f5',
  link: '#c4c1ff',
} as const

export const status = {
  light: {
    success: '#007a3d',
    successSurface: '#e8f8ef',
    danger: '#c8102e',
    dangerHover: '#ab0d27',
    dangerSurface: '#fff0f2',
    warning: '#8a5300',
    warningSurface: '#fff6e3',
  },
  dark: {
    success: '#4ade8a',
    successSurface: '#0f2e2c',
    danger: '#ff8a9b',
    dangerHover: '#ab0d27',
    dangerSurface: '#361431',
    warning: '#ffd27a',
    warningSurface: '#33261f',
  },
} as const

/** The stops of the gradient mesh, the brand's backdrop (ui/GradientMesh.tsx). */
export const mesh = {
  cream: '#f5e9d4',
  sherbet: '#ffb879',
  lavender: '#c4b5ff',
  indigo: '#533afd',
  ruby: '#ea2261',
  magenta: '#f96bee',
} as const

/**
 * Inter with Noto Sans Thai: Latin and digits from the first, Thai from the
 * second. Both are served by the app itself (main.tsx), so the system fonts
 * after them are only a fallback.
 */
export const fontFamily = {
  base: "'Inter Variable', 'Noto Sans Thai Variable', system-ui, -apple-system, 'Noto Sans Thai', sans-serif",
  mono: "ui-monospace, 'SF Mono', Menlo, Consolas, 'Courier New', monospace",
} as const

export const radius = {
  /** Buttons, checkboxes, tags: near-square, decisive. */
  small: '4px',
  /** Inputs, menus, folder rows. */
  medium: '6px',
  /** Message rows, notices. */
  large: '8px',
  /** Cards and dialogs. */
  surface: '12px',
  /** Status tags and counts only; never buttons. */
  pill: '999px',
} as const

export const shadow = {
  light: {
    surface: '0 1px 3px rgba(0, 55, 112, 0.08)',
    raised: '0 8px 24px rgba(0, 55, 112, 0.10), 0 2px 6px rgba(0, 55, 112, 0.06)',
    overlay: '0 30px 60px -12px rgba(50, 50, 93, 0.25), 0 18px 36px -18px rgba(0, 0, 0, 0.22)',
  },
  dark: {
    surface: '0 1px 3px rgba(0, 0, 0, 0.5)',
    raised: '0 8px 24px rgba(0, 0, 0, 0.55), 0 2px 6px rgba(0, 0, 0, 0.4)',
    overlay: '0 30px 60px -12px rgba(0, 0, 0, 0.75), 0 18px 36px -18px rgba(0, 0, 0, 0.6)',
  },
} as const

/** Fixed sizes of the app's frame. */
export const size = {
  topBar: '56px',
  folderNav: '232px',
  /** Gives way on a small laptop, so the message beside it keeps room for its words. */
  listPane: 'clamp(280px, 32vw, 400px)',
  /** The widest a page of the admin gets. */
  page: '1120px',
  /** The widest the card of an open message gets. */
  message: '960px',
  /** A form that stands alone on a page, such as sign-in. */
  formCard: '400px',
  /** A row of the message list, in px: the list is virtual and must know it. */
  messageRow: 84,
} as const

/** The folder rail is navy in light and dark alike, like a console's side bar. */
export const rail = {
  background: neutral.navy,
  foreground: '#c9cdf2',
  foregroundStrong: '#ffffff',
  hover: 'rgba(255, 255, 255, 0.08)',
  selected: 'rgba(255, 255, 255, 0.16)',
  count: 'rgba(255, 255, 255, 0.14)',
  focus: indigo.subdued,
  /** A rim of light, so the indigo button does not sink into the navy. */
  edge: '0 0 0 1px rgba(255, 255, 255, 0.22)',
} as const

/**
 * Where controls are worked with a finger, or a window as narrow as a phone's or
 * a tablet's: there they are made tall enough to tap without missing.
 */
export const TOUCH_MEDIA = '@media (pointer: coarse), (max-width: 900px)'
export const TOUCH_SIZE = '40px'
