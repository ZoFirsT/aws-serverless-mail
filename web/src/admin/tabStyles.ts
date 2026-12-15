import { makeStyles, tokens } from '@fluentui/react-components'

/** The layout every admin tab shares: a toolbar, a notice, then a table. */
export const useTabStyles = makeStyles({
  stack: { display: 'grid', gap: tokens.spacingVerticalM },
  toolbar: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS, flexWrap: 'wrap' },
  hint: { color: tokens.colorNeutralForeground3, flexGrow: 1 },
  muted: { color: tokens.colorNeutralForeground3 },
  actions: { display: 'flex', gap: tokens.spacingHorizontalXS, justifyContent: 'flex-end' },
  actionsCell: { width: '160px' },
  wrap: { wordBreak: 'break-word' },
})
