import { Button, type ButtonProps, Tooltip, buttonClassNames, makeStyles, mergeClasses } from '@fluentui/react-components'
import type { MouseEventHandler, ReactElement, Ref } from 'react'

/** Widths of the toolbar itself, not the window: the reading pane shares it with the list. */
const SHORT_OF_ROOM = '@container (max-width: 900px)'
const NO_ROOM = '@container (max-width: 520px)'

/** The label leaves the screen but stays the button's name; the tooltip shows it. */
const HIDDEN_LABEL = { position: 'absolute', width: '1px', height: '1px', overflow: 'hidden', clipPath: 'inset(50%)' } as const
const ICON_ONLY = {
  minWidth: '32px',
  paddingLeft: '5px',
  paddingRight: '5px',
  [`& .${buttonClassNames.icon}`]: { marginRight: 0 },
} as const

const useStyles = makeStyles({
  button: { minWidth: 'auto', flexShrink: 0, whiteSpace: 'nowrap', [NO_ROOM]: ICON_ONLY },
  secondary: { [SHORT_OF_ROOM]: ICON_ONLY },
  label: { [NO_ROOM]: HIDDEN_LABEL },
  secondaryLabel: { [SHORT_OF_ROOM]: HIDDEN_LABEL },
})

interface ToolbarActionProps extends Pick<ButtonProps, 'disabled' | 'disabledFocusable' | 'aria-pressed'> {
  readonly label: string
  readonly icon: ReactElement
  /** Keeps its words longest as the room runs out. */
  readonly primary?: boolean
  readonly onClick?: MouseEventHandler<HTMLButtonElement>
  readonly ref?: Ref<HTMLButtonElement>
}

/**
 * A button of the reading pane's toolbar. With its words the toolbar is wider
 * than a phone, and than the reading pane of a laptop, so the words give way
 * to the icon as the room runs out (#114).
 */
export function ToolbarAction({ label, icon, primary = false, ref, ...button }: ToolbarActionProps) {
  const styles = useStyles()
  return (
    <Tooltip content={label} relationship="label">
      <Button {...button} ref={ref} appearance="subtle" icon={icon} className={mergeClasses(styles.button, !primary && styles.secondary)}>
        <span className={mergeClasses(styles.label, !primary && styles.secondaryLabel)}>{label}</span>
      </Button>
    </Tooltip>
  )
}
