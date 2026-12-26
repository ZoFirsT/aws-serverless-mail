import { makeStyles, tokens } from '@fluentui/react-components'

/** The layout every admin tab shares: a toolbar, a notice, then a table. */
export const useTabStyles = makeStyles({
  stack: { display: 'grid', gap: tokens.spacingVerticalM },
  toolbar: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS, flexWrap: 'wrap' },
  hint: { color: tokens.colorNeutralForeground3, flexGrow: 1 },
  muted: { color: tokens.colorNeutralForeground3 },
  actions: { display: 'flex', gap: tokens.spacingHorizontalXS, justifyContent: 'flex-end', whiteSpace: 'nowrap' },
  actionsCell: { width: '160px' },
  // The columns share the width evenly unless told: an address needs more than the rest.
  addressCell: { width: '34%' },
  menuCell: { width: '120px' },
  person: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS },
  address: { minWidth: 0 },
  // A long domain after the name field leaves the field room to type in.
  suffix: { display: 'block', flexShrink: 0, maxWidth: '60%', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  // On a phone the table is a list: nothing in it is off to the side.
  stacked: { minWidth: 0 },
  narrowMenuCell: { width: '56px' },
  srOnly: { position: 'absolute', width: '1px', height: '1px', overflow: 'hidden', clipPath: 'inset(50%)', whiteSpace: 'nowrap' },
  facts: {
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    columnGap: tokens.spacingHorizontalS,
    fontSize: tokens.fontSizeBase200,
    color: tokens.colorNeutralForeground3,
  },
  // Red in every state, icon too: the action destroys something for good.
  danger: {
    color: tokens.colorStatusDangerForeground1,
    ':hover': { color: tokens.colorStatusDangerForeground1, '& .fui-MenuItem__icon': { color: tokens.colorStatusDangerForeground1 } },
    '& .fui-MenuItem__icon': { color: tokens.colorStatusDangerForeground1 },
  },
  wrap: { wordBreak: 'break-word' },
})
