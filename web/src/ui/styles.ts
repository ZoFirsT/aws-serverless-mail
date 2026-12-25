import { makeStyles, tokens } from '@fluentui/react-components'
import { radius, size } from '../design/tokens'
import { NARROW_MEDIA } from '../shell/useNarrow'

/** The few looks every screen shares (docs/design-system.md), so no screen writes its own. */
export const useUiStyles = makeStyles({
  // What a page's content lies on: a white card on the canvas, with a hairline.
  surface: {
    backgroundColor: tokens.colorNeutralBackground1,
    borderRadius: radius.surface,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    boxShadow: tokens.shadow4,
    // On a phone a surface is the whole screen, edge to edge.
    [NARROW_MEDIA]: { borderRadius: 0, borderTopStyle: 'none', borderRightStyle: 'none', borderBottomStyle: 'none', borderLeftStyle: 'none', boxShadow: 'none' },
  },
  // A group of settings inside a surface: a box of its own, with a heading.
  section: {
    display: 'grid',
    gap: tokens.spacingVerticalS,
    alignContent: 'start',
    justifyItems: 'start',
    padding: tokens.spacingHorizontalXXL,
    backgroundColor: tokens.colorNeutralBackground1,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    borderRadius: radius.surface,
    boxShadow: tokens.shadow4,
    [NARROW_MEDIA]: { padding: tokens.spacingHorizontalL },
  },
  // The top of a page or pane: its title, and its main action at the end.
  pageHeader: {
    display: 'flex',
    alignItems: 'center',
    flexWrap: 'wrap',
    gap: tokens.spacingHorizontalM,
    padding: `${tokens.spacingVerticalL} 0 ${tokens.spacingVerticalXXL}`,
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalM} 0 ${tokens.spacingVerticalL}` },
  },
  // What a page holds under its header.
  pageBody: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM },
  // A page of its own in a column that does not get too wide.
  column: { boxSizing: 'border-box', width: '100%', maxWidth: size.page, marginLeft: 'auto', marginRight: 'auto' },
  // The large, light titles of a page. Thai has marks above and below, so it keeps its own spacing.
  display: {
    margin: 0,
    fontSize: '32px',
    lineHeight: '40px',
    fontWeight: 300,
    letterSpacing: '-0.02em',
    color: tokens.colorNeutralForeground1,
    ':lang(th)': { letterSpacing: 0, lineHeight: '48px' },
    [NARROW_MEDIA]: { fontSize: '26px', lineHeight: '34px', ':lang(th)': { lineHeight: '40px' } },
  },
  title: {
    margin: 0,
    fontSize: '24px',
    lineHeight: '32px',
    fontWeight: 300,
    letterSpacing: '-0.01em',
    ':lang(th)': { letterSpacing: 0, lineHeight: '38px' },
  },
  // Figures that line up: times, sizes and counts.
  numeric: { fontVariantNumeric: 'tabular-nums' },
  muted: { color: tokens.colorNeutralForeground3 },
  /** Off the screen, still read out. */
  visuallyHidden: {
    position: 'absolute',
    width: '1px',
    height: '1px',
    overflow: 'hidden',
    clip: 'rect(0 0 0 0)',
    whiteSpace: 'nowrap',
  },
})
