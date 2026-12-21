import { makeStyles, tokens } from '@fluentui/react-components'
import { radius } from '../design/tokens'
import { NARROW_MEDIA } from '../shell/useNarrow'

/** The few looks every screen shares (docs/design-system.md), so no screen writes its own. */
export const useUiStyles = makeStyles({
  // What a page's content lies on: paper on the canvas, with round corners.
  surface: {
    backgroundColor: tokens.colorNeutralBackground1,
    borderRadius: radius.surface,
    boxShadow: tokens.shadow4,
    // On a phone a surface is the whole screen, edge to edge.
    [NARROW_MEDIA]: { borderRadius: 0, boxShadow: 'none' },
  },
  // A group of settings inside a surface: a box of its own, with a heading.
  section: {
    display: 'grid',
    gap: tokens.spacingVerticalS,
    justifyItems: 'start',
    padding: `${tokens.spacingVerticalL} ${tokens.spacingHorizontalXL}`,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    borderRadius: radius.large,
    [NARROW_MEDIA]: { padding: tokens.spacingHorizontalL },
  },
  // The top of a page or pane: its title, and its main action at the end.
  pageHeader: {
    display: 'flex',
    alignItems: 'center',
    flexWrap: 'wrap',
    gap: tokens.spacingHorizontalM,
    padding: `${tokens.spacingVerticalXL} ${tokens.spacingHorizontalXXL} ${tokens.spacingVerticalM}`,
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalL} ${tokens.spacingHorizontalL} ${tokens.spacingVerticalM}` },
  },
  // What a page holds under its header, with the same edges.
  pageBody: {
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalXXL} ${tokens.spacingVerticalXXL}`,
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL} ${tokens.spacingVerticalXL}` },
  },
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
