import { Body1, makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import type { ReactElement, ReactNode } from 'react'

const useStyles = makeStyles({
  root: {
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    justifyContent: 'center',
    gap: tokens.spacingVerticalM,
    padding: `${tokens.spacingVerticalXXXL} ${tokens.spacingHorizontalXXL}`,
    textAlign: 'center',
    color: tokens.colorNeutralForeground3,
    ':focus-visible': { outline: `2px solid ${tokens.colorStrokeFocus2}`, outlineOffset: '-2px' },
  },
  // Fills what is left of its pane, with the words in the middle.
  fill: { flexGrow: 1, minHeight: 0 },
  // The icon sits on a round wash of the brand's color.
  icon: {
    display: 'grid',
    placeItems: 'center',
    width: '88px',
    height: '88px',
    borderRadius: tokens.borderRadiusCircular,
    color: tokens.colorBrandForeground1,
    backgroundImage: `radial-gradient(circle at 30% 25%, ${tokens.colorBrandBackground2Hover}, ${tokens.colorBrandBackground2})`,
  },
  actions: { display: 'flex', flexWrap: 'wrap', justifyContent: 'center', gap: tokens.spacingHorizontalS },
})

interface EmptyStateProps {
  /** A large icon that says what is missing; decoration, so it has no name. */
  readonly icon?: ReactElement
  /** What is not here, in a sentence. */
  readonly children: ReactNode
  /** What the reader can do about it. */
  readonly actions?: ReactNode
  readonly fill?: boolean
  readonly id?: string
  /** -1 where focus is sent here when the last thing in a list goes away. */
  readonly tabIndex?: number
  readonly role?: 'status'
}

/** A place with nothing in it yet: an icon, a sentence, and what to do next. */
export function EmptyState({ icon, children, actions, fill = false, id, tabIndex, role }: EmptyStateProps) {
  const styles = useStyles()
  return (
    <div id={id} tabIndex={tabIndex} className={mergeClasses(styles.root, fill && styles.fill)}>
      {icon && (
        <span className={styles.icon} aria-hidden>
          {icon}
        </span>
      )}
      <Body1 role={role}>{children}</Body1>
      {actions && <div className={styles.actions}>{actions}</div>}
    </div>
  )
}
