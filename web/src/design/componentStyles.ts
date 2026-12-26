/* eslint-disable react/immutability -- A Fluent style hook is handed the component's state to change: that is its contract. */
import {
  type ButtonState,
  type DialogSurfaceState,
  type DialogTitleState,
  type DrawerBodyState,
  type DrawerFooterState,
  type DrawerHeaderState,
  type DrawerHeaderTitleState,
  type FieldState,
  type FluentProviderCustomStyleHooks,
  type InputState,
  type MenuItemState,
  type MenuPopoverState,
  type MessageBarState,
  type NavItemState,
  type SelectState,
  type TableCellState,
  type TableHeaderCellState,
  type TableRowState,
  type TextareaState,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { iconFilledClassName, iconRegularClassName } from '@fluentui/react-icons'
import { TOUCH_MEDIA, TOUCH_SIZE, radius, rail } from './tokens'

/**
 * How this app's controls differ from Fluent's own look, in one place
 * (docs/design-system.md): the provider hands these to every button, input,
 * dialog, menu and table, so no screen restyles a control by itself.
 */

const ICONS = `& .${iconFilledClassName}, & .${iconRegularClassName}`

/** The same color on all four sides; Griffel takes no border shorthand. */
const border = (color: string) => ({
  borderTopColor: color,
  borderRightColor: color,
  borderBottomColor: color,
  borderLeftColor: color,
})

const useButtonStyles = makeStyles({
  base: { borderRadius: radius.small, fontWeight: tokens.fontWeightMedium, [TOUCH_MEDIA]: { minHeight: TOUCH_SIZE } },
  // Fluent holds a small icon button to 24 px; a finger needs a little more. Not
  // the full height in width: nine of them share a phone's width over a message.
  iconOnly: { [TOUCH_MEDIA]: { minWidth: '32px', maxWidth: 'none' } },
  primary: { boxShadow: tokens.shadow4 },
  // The second action of a screen: indigo words in a quiet indigo outline.
  secondary: {
    color: tokens.colorBrandForeground1,
    ...border(tokens.colorBrandStroke2),
    ':hover': {
      color: tokens.colorBrandForeground1,
      backgroundColor: tokens.colorBrandBackground2,
      ...border(tokens.colorBrandStroke1),
      [ICONS]: { color: tokens.colorBrandForeground1 },
    },
    // The deeper tint needs the deeper indigo to stay readable on it.
    ':hover:active': {
      color: tokens.colorBrandForeground2,
      backgroundColor: tokens.colorBrandBackground2Hover,
      ...border(tokens.colorBrandStroke1),
    },
  },
})

const useControlStyles = makeStyles({
  // A field in a grid keeps the width of its text box, and would push a dialog
  // wider than a phone: let it shrink.
  shrinks: { minWidth: 0, maxWidth: '100%' },
  touch: { [TOUCH_MEDIA]: { minHeight: TOUCH_SIZE } },
  // One border all the way round, and a ring instead of Fluent's underline.
  noUnderline: { '::after': { display: 'none' } },
  border: {
    borderRadius: radius.medium,
    ...border(tokens.colorNeutralStrokeAccessible),
    ':hover': border(tokens.colorNeutralStrokeAccessibleHover),
  },
  ring: {
    ':focus-within': {
      ...border(tokens.colorCompoundBrandStroke),
      boxShadow: `0 0 0 1px ${tokens.colorCompoundBrandStroke}, 0 0 0 4px ${tokens.colorBrandBackground2}`,
      // A pointer over the field it is typing in must not grey the border again.
      ':hover': border(tokens.colorCompoundBrandStroke),
    },
    ':focus': {
      ...border(tokens.colorCompoundBrandStroke),
      boxShadow: `0 0 0 1px ${tokens.colorCompoundBrandStroke}, 0 0 0 4px ${tokens.colorBrandBackground2}`,
    },
  },
  rounded: { borderRadius: radius.medium },
})

const useDangerStyles = makeStyles({
  // An action that destroys something: red, so it is not taken for the usual one.
  outline: {
    color: tokens.colorStatusDangerForeground1,
    ...border(tokens.colorStatusDangerForeground1),
    ':hover': {
      color: tokens.colorStatusDangerForeground1,
      backgroundColor: tokens.colorStatusDangerBackground1,
      ...border(tokens.colorStatusDangerForeground1),
      [ICONS]: { color: tokens.colorStatusDangerForeground1 },
    },
    ':hover:active': { color: tokens.colorStatusDangerForeground1, backgroundColor: tokens.colorStatusDangerBackground1 },
  },
  solid: {
    color: tokens.colorNeutralForegroundStaticInverted,
    backgroundColor: tokens.colorStatusDangerBackground3,
    ':hover': { color: tokens.colorNeutralForegroundStaticInverted, backgroundColor: tokens.colorStatusDangerBackground3Hover },
    ':hover:active': { color: tokens.colorNeutralForegroundStaticInverted, backgroundColor: tokens.colorStatusDangerBackground3Pressed },
  },
})

/** What a button sets as data-tone to be the red, destroying kind. */
export const DANGER_TONE = 'danger'

const useFieldStyles = makeStyles({
  label: { fontWeight: tokens.fontWeightMedium, color: tokens.colorNeutralForeground2 },
})

const useMessageBarStyles = makeStyles({
  // In a column that is short of room a notice keeps its height, or its words spill out of it.
  root: { borderRadius: radius.large, flexShrink: 0 },
})

const useDialogStyles = makeStyles({
  surface: { borderRadius: radius.surface, boxShadow: tokens.shadow64 },
  // Large and light, as the pages' titles are; Thai needs the taller line. An address has no space to break at.
  title: { overflowWrap: 'anywhere', fontSize: '22px', lineHeight: '30px', fontWeight: 300, letterSpacing: '-0.01em', ':lang(th)': { letterSpacing: 0, lineHeight: '34px' } },
})

// Every side panel: its title and its buttons stand apart from what scrolls between them.
const useDrawerStyles = makeStyles({
  header: { borderBottom: `1px solid ${tokens.colorNeutralStroke2}`, paddingBottom: tokens.spacingVerticalL },
  body: { paddingTop: tokens.spacingVerticalL, paddingBottom: tokens.spacingVerticalL },
  footer: { borderTop: `1px solid ${tokens.colorNeutralStroke2}` },
})

const useMenuStyles = makeStyles({
  popover: { borderRadius: radius.large, boxShadow: tokens.shadow16, border: `1px solid ${tokens.colorNeutralStroke2}` },
})

// The folders are the only Nav, and their rail is navy in light and dark alike.
const useNavItemStyles = makeStyles({
  root: {
    borderRadius: radius.medium,
    backgroundColor: tokens.colorTransparentBackground,
    color: rail.foreground,
    [ICONS]: { color: rail.foreground },
    ':hover': { backgroundColor: rail.hover, color: rail.foregroundStrong, [ICONS]: { color: rail.foregroundStrong } },
    ':active': { backgroundColor: rail.selected, color: rail.foregroundStrong },
    ':focus-visible': { outline: `2px solid ${rail.focus}`, outlineOffset: '-2px' },
  },
  // The open folder is a veil of light over the navy, so it needs no marker beside it.
  selected: {
    backgroundColor: rail.selected,
    color: rail.foregroundStrong,
    fontWeight: tokens.fontWeightSemibold,
    [ICONS]: { color: rail.foregroundStrong },
    '::after': { display: 'none' },
    ':hover': { backgroundColor: rail.selected, color: rail.foregroundStrong },
  },
})

const useTableStyles = makeStyles({
  head: { fontWeight: tokens.fontWeightMedium, fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground3 },
  // Money, sizes and counts line up in a column.
  cell: { fontVariantNumeric: 'tabular-nums' },
  row: { ':hover': { backgroundColor: tokens.colorNeutralBackground1Hover, color: tokens.colorNeutralForeground1 } },
})

const isInvalid = (control: { readonly 'aria-invalid'?: unknown }): boolean => `${control['aria-invalid']}` === 'true'

function useButtonRecipe(state: unknown): void {
  const button = state as ButtonState
  const styles = useButtonStyles()
  const enabled = !button.disabled && !button.disabledFocusable
  const dangerStyles = useDangerStyles()
  const danger = enabled && (button.root as { readonly 'data-tone'?: unknown })['data-tone'] === DANGER_TONE
  const primary = button.appearance === 'primary'
  button.root.className = mergeClasses(
    button.root.className,
    styles.base,
    button.iconOnly && styles.iconOnly,
    enabled && primary && styles.primary,
    enabled && button.appearance === 'secondary' && styles.secondary,
    danger && !primary && dangerStyles.outline,
    danger && primary && dangerStyles.solid,
  )
}

/** Only the size for a finger: a toolbar's buttons keep their own quiet look. */
function useToolbarButtonRecipe(state: unknown): void {
  const button = state as ButtonState
  const styles = useButtonStyles()
  button.root.className = mergeClasses(button.root.className, styles.base, button.iconOnly && styles.iconOnly)
}

function useInputRecipe(state: unknown): void {
  const input = state as InputState
  const styles = useControlStyles()
  input.input.className = mergeClasses(input.input.className, styles.shrinks)
  input.root.className = mergeClasses(input.root.className, styles.shrinks, styles.touch)
  if (input.appearance !== 'outline') {
    return
  }
  const live = !input.input.disabled && !isInvalid(input.input)
  input.root.className = mergeClasses(
    input.root.className,
    styles.rounded,
    styles.noUnderline,
    live && styles.border,
    !input.input.disabled && styles.ring,
  )
}

function useTextareaRecipe(state: unknown): void {
  const textarea = state as TextareaState
  const styles = useControlStyles()
  if (textarea.appearance !== 'outline') {
    return
  }
  const live = !textarea.textarea.disabled && !isInvalid(textarea.textarea)
  textarea.root.className = mergeClasses(
    textarea.root.className,
    styles.rounded,
    styles.noUnderline,
    live && styles.border,
    !textarea.textarea.disabled && styles.ring,
  )
}

function useSelectRecipe(state: unknown): void {
  const select = state as SelectState
  const styles = useControlStyles()
  if (select.appearance !== 'outline') {
    return
  }
  const live = !select.select.disabled && !isInvalid(select.select)
  select.root.className = mergeClasses(select.root.className, styles.shrinks, styles.noUnderline)
  select.select.className = mergeClasses(select.select.className, styles.shrinks, styles.touch, styles.rounded, live && styles.border, !select.select.disabled && styles.ring)
}

function useFieldRecipe(state: unknown): void {
  const field = state as FieldState
  const styles = useFieldStyles()
  if (field.label) {
    field.label.className = mergeClasses(field.label.className, styles.label)
  }
}

function useMessageBarRecipe(state: unknown): void {
  const bar = state as MessageBarState
  const styles = useMessageBarStyles()
  bar.root.className = mergeClasses(bar.root.className, styles.root)
}

function useDialogSurfaceRecipe(state: unknown): void {
  const dialog = state as DialogSurfaceState
  const styles = useDialogStyles()
  dialog.root.className = mergeClasses(dialog.root.className, styles.surface)
}

function useDialogTitleRecipe(state: unknown): void {
  const title = state as DialogTitleState
  const styles = useDialogStyles()
  title.root.className = mergeClasses(title.root.className, styles.title)
}

function useDrawerTitleRecipe(state: unknown): void {
  const header = state as DrawerHeaderTitleState
  const styles = useDialogStyles()
  if (header.heading) {
    header.heading.className = mergeClasses(header.heading.className, styles.title)
  }
}

function useDrawerHeaderRecipe(state: unknown): void {
  const header = state as DrawerHeaderState
  const styles = useDrawerStyles()
  header.root.className = mergeClasses(header.root.className, styles.header)
}

function useDrawerBodyRecipe(state: unknown): void {
  const body = state as DrawerBodyState
  const styles = useDrawerStyles()
  body.root.className = mergeClasses(body.root.className, styles.body)
}

function useDrawerFooterRecipe(state: unknown): void {
  const footer = state as DrawerFooterState
  const styles = useDrawerStyles()
  footer.root.className = mergeClasses(footer.root.className, styles.footer)
}

function useMenuPopoverRecipe(state: unknown): void {
  const popover = state as MenuPopoverState
  const styles = useMenuStyles()
  popover.root.className = mergeClasses(popover.root.className, styles.popover)
}

function useNavItemRecipe(state: unknown): void {
  const item = state as NavItemState
  const styles = useNavItemStyles()
  item.root.className = mergeClasses(item.root.className, styles.root, item.selected && styles.selected)
}

function useTableHeaderCellRecipe(state: unknown): void {
  const cell = state as TableHeaderCellState
  const styles = useTableStyles()
  cell.root.className = mergeClasses(cell.root.className, styles.head)
}

function useTableCellRecipe(state: unknown): void {
  const cell = state as TableCellState
  const styles = useTableStyles()
  cell.root.className = mergeClasses(cell.root.className, styles.cell)
}

function useTableRowRecipe(state: unknown): void {
  const row = state as TableRowState
  const styles = useTableStyles()
  row.root.className = mergeClasses(row.root.className, styles.row)
}

const useMenuItemTouchStyles = makeStyles({
  root: { [TOUCH_MEDIA]: { minHeight: TOUCH_SIZE, alignItems: 'center' } },
})

function useMenuItemRecipe(state: unknown): void {
  const item = state as MenuItemState
  const styles = useMenuItemTouchStyles()
  item.root.className = mergeClasses(item.root.className, styles.root)
}

export const componentStyles: FluentProviderCustomStyleHooks = {
  useMenuItemStyles_unstable: useMenuItemRecipe,
  useMenuItemRadioStyles_unstable: useMenuItemRecipe,
  useButtonStyles_unstable: useButtonRecipe,
  useMenuButtonStyles_unstable: useButtonRecipe,
  useToggleButtonStyles_unstable: useButtonRecipe,
  // A toolbar's buttons have hooks of their own.
  useToolbarButtonStyles_unstable: useToolbarButtonRecipe,
  useToolbarToggleButtonStyles_unstable: useToolbarButtonRecipe,
  useInputStyles_unstable: useInputRecipe,
  useSearchBoxStyles_unstable: useInputRecipe,
  useTextareaStyles_unstable: useTextareaRecipe,
  useSelectStyles_unstable: useSelectRecipe,
  useFieldStyles_unstable: useFieldRecipe,
  useMessageBarStyles_unstable: useMessageBarRecipe,
  useDialogSurfaceStyles_unstable: useDialogSurfaceRecipe,
  useDialogTitleStyles_unstable: useDialogTitleRecipe,
  useDrawerHeaderTitleStyles_unstable: useDrawerTitleRecipe,
  useDrawerHeaderStyles_unstable: useDrawerHeaderRecipe,
  useDrawerBodyStyles_unstable: useDrawerBodyRecipe,
  useDrawerFooterStyles_unstable: useDrawerFooterRecipe,
  useMenuPopoverStyles_unstable: useMenuPopoverRecipe,
  useNavItemStyles_unstable: useNavItemRecipe,
  useTableHeaderCellStyles_unstable: useTableHeaderCellRecipe,
  useTableCellStyles_unstable: useTableCellRecipe,
  useTableRowStyles_unstable: useTableRowRecipe,
}
