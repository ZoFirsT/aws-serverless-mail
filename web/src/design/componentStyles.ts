/* eslint-disable react/immutability -- A Fluent style hook is handed the component's state to change: that is its contract. */
import {
  type ButtonState,
  type FieldState,
  type FluentProviderCustomStyleHooks,
  type InputState,
  type MessageBarState,
  type NavItemState,
  type SelectState,
  type TableHeaderCellState,
  type TextareaState,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { iconFilledClassName, iconRegularClassName } from '@fluentui/react-icons'
import { radius } from './tokens'

/**
 * How this app's controls differ from Fluent's own look, in one place
 * (docs/design-system.md): the provider hands these to every button, input,
 * notice and table, so no screen restyles a control by itself.
 */

const useButtonStyles = makeStyles({
  base: { borderRadius: radius.pill },
  // The second action of a screen: an outline in the blue of links.
  secondary: {
    color: tokens.colorBrandForeground1,
    borderTopColor: tokens.colorBrandStroke1,
    borderRightColor: tokens.colorBrandStroke1,
    borderBottomColor: tokens.colorBrandStroke1,
    borderLeftColor: tokens.colorBrandStroke1,
    ':hover': {
      color: tokens.colorBrandForeground1,
      backgroundColor: tokens.colorBrandBackground2,
      borderTopColor: tokens.colorBrandStroke1,
      borderRightColor: tokens.colorBrandStroke1,
      borderBottomColor: tokens.colorBrandStroke1,
      borderLeftColor: tokens.colorBrandStroke1,
      [`& .${iconFilledClassName}, & .${iconRegularClassName}`]: { color: tokens.colorBrandForeground1 },
    },
    // The deeper tint needs the deeper blue to stay readable on it.
    ':hover:active': {
      color: tokens.colorBrandForeground2,
      backgroundColor: tokens.colorBrandBackground2Hover,
      borderTopColor: tokens.colorBrandStroke1,
      borderRightColor: tokens.colorBrandStroke1,
      borderBottomColor: tokens.colorBrandStroke1,
      borderLeftColor: tokens.colorBrandStroke1,
    },
  },
})

const useControlStyles = makeStyles({
  // One border all the way round, and a ring instead of Fluent's underline.
  noUnderline: { '::after': { display: 'none' } },
  border: {
    borderRadius: radius.medium,
    borderTopColor: tokens.colorNeutralStrokeAccessible,
    borderRightColor: tokens.colorNeutralStrokeAccessible,
    borderBottomColor: tokens.colorNeutralStrokeAccessible,
    borderLeftColor: tokens.colorNeutralStrokeAccessible,
    ':hover': {
      borderTopColor: tokens.colorNeutralStrokeAccessibleHover,
      borderRightColor: tokens.colorNeutralStrokeAccessibleHover,
      borderBottomColor: tokens.colorNeutralStrokeAccessibleHover,
      borderLeftColor: tokens.colorNeutralStrokeAccessibleHover,
    },
  },
  ring: {
    ':focus-within': {
      borderTopColor: tokens.colorCompoundBrandStroke,
      borderRightColor: tokens.colorCompoundBrandStroke,
      borderBottomColor: tokens.colorCompoundBrandStroke,
      borderLeftColor: tokens.colorCompoundBrandStroke,
      boxShadow: `0 0 0 1px ${tokens.colorCompoundBrandStroke}`,
      // A pointer over the field it is typing in must not grey the border again.
      ':hover': {
        borderTopColor: tokens.colorCompoundBrandStroke,
        borderRightColor: tokens.colorCompoundBrandStroke,
        borderBottomColor: tokens.colorCompoundBrandStroke,
        borderLeftColor: tokens.colorCompoundBrandStroke,
      },
    },
    ':focus': {
      borderTopColor: tokens.colorCompoundBrandStroke,
      borderRightColor: tokens.colorCompoundBrandStroke,
      borderBottomColor: tokens.colorCompoundBrandStroke,
      borderLeftColor: tokens.colorCompoundBrandStroke,
      boxShadow: `0 0 0 1px ${tokens.colorCompoundBrandStroke}`,
    },
  },
  rounded: { borderRadius: radius.medium },
})

const useDangerStyles = makeStyles({
  // An action that destroys something: red, so it is not taken for the usual one.
  outline: {
    color: tokens.colorStatusDangerForeground1,
    borderTopColor: tokens.colorStatusDangerForeground1,
    borderRightColor: tokens.colorStatusDangerForeground1,
    borderBottomColor: tokens.colorStatusDangerForeground1,
    borderLeftColor: tokens.colorStatusDangerForeground1,
    ':hover': {
      color: tokens.colorStatusDangerForeground1,
      backgroundColor: tokens.colorStatusDangerBackground1,
      borderTopColor: tokens.colorStatusDangerForeground1,
      borderRightColor: tokens.colorStatusDangerForeground1,
      borderBottomColor: tokens.colorStatusDangerForeground1,
      borderLeftColor: tokens.colorStatusDangerForeground1,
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
  label: { fontWeight: tokens.fontWeightSemibold },
})

const useMessageBarStyles = makeStyles({
  root: { borderRadius: radius.large },
})

const useNavItemStyles = makeStyles({
  // On the canvas a folder has no box of its own until the pointer is on it.
  root: {
    borderRadius: radius.medium,
    backgroundColor: tokens.colorTransparentBackground,
    ':hover': { backgroundColor: tokens.colorSubtleBackgroundHover },
    ':active': { backgroundColor: tokens.colorSubtleBackgroundPressed },
  },
  // The open folder is a tinted row, so it needs no marker beside it.
  selected: {
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    '::after': { display: 'none' },
    ':hover': { backgroundColor: tokens.colorBrandBackground2Hover, color: tokens.colorBrandForeground2 },
  },
})

const useTableHeaderCellStyles = makeStyles({
  root: { fontWeight: tokens.fontWeightSemibold, color: tokens.colorNeutralForeground2 },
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
    enabled && button.appearance === 'secondary' && styles.secondary,
    danger && !primary && dangerStyles.outline,
    danger && primary && dangerStyles.solid,
  )
}

function useInputRecipe(state: unknown): void {
  const input = state as InputState
  const styles = useControlStyles()
  if (input.appearance !== 'outline') {
    return
  }
  const live = !input.input.disabled && !isInvalid(input.input)
  input.root.className = mergeClasses(input.root.className, styles.rounded, styles.noUnderline, live && styles.border, !input.input.disabled && styles.ring)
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
  select.root.className = mergeClasses(select.root.className, styles.noUnderline)
  select.select.className = mergeClasses(select.select.className, styles.rounded, live && styles.border, !select.select.disabled && styles.ring)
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

function useNavItemRecipe(state: unknown): void {
  const item = state as NavItemState
  const styles = useNavItemStyles()
  item.root.className = mergeClasses(item.root.className, styles.root, item.selected && styles.selected)
}

function useTableHeaderCellRecipe(state: unknown): void {
  const cell = state as TableHeaderCellState
  const styles = useTableHeaderCellStyles()
  cell.root.className = mergeClasses(cell.root.className, styles.root)
}

export const componentStyles: FluentProviderCustomStyleHooks = {
  useButtonStyles_unstable: useButtonRecipe,
  useMenuButtonStyles_unstable: useButtonRecipe,
  useToggleButtonStyles_unstable: useButtonRecipe,
  useInputStyles_unstable: useInputRecipe,
  useSearchBoxStyles_unstable: useInputRecipe,
  useTextareaStyles_unstable: useTextareaRecipe,
  useSelectStyles_unstable: useSelectRecipe,
  useFieldStyles_unstable: useFieldRecipe,
  useMessageBarStyles_unstable: useMessageBarRecipe,
  useNavItemStyles_unstable: useNavItemRecipe,
  useTableHeaderCellStyles_unstable: useTableHeaderCellRecipe,
}
