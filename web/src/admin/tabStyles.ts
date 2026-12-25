import { makeStyles, tokens } from '@fluentui/react-components'

/** The layout every admin tab shares: a toolbar, a notice, then a table. */
export const useTabStyles = makeStyles({
  stack: { display: 'grid', gap: tokens.spacingVerticalM },
  toolbar: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS, flexWrap: 'wrap' },
  hint: { color: tokens.colorNeutralForeground3, flexGrow: 1 },
  muted: { color: tokens.colorNeutralForeground3 },
  actions: { display: 'flex', gap: tokens.spacingHorizontalXS, justifyContent: 'flex-end', whiteSpace: 'nowrap' },
  actionsCell: { width: '160px' },
  // Mailboxes have up to three actions; in Thai the longest needs this much to stay on one line.
  wideActionsCell: { width: '256px' },
  wideActionsTable: { minWidth: '760px' },
  // Red in every state, icon too: the action destroys something for good.
  danger: {
    color: tokens.colorStatusDangerForeground1,
    ':hover': { color: tokens.colorStatusDangerForeground1, '& .fui-MenuItem__icon': { color: tokens.colorStatusDangerForeground1 } },
    '& .fui-MenuItem__icon': { color: tokens.colorStatusDangerForeground1 },
  },
  wrap: { wordBreak: 'break-word' },
})
