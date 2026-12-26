import { Table, type TableProps, makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import { radius } from '../design/tokens'
import { useNarrow } from '../shell/useNarrow'

const useStyles = makeStyles({
  // A card of its own. The table scrolls in it, not the page. minWidth: in a grid, the box would grow with the table.
  scroll: {
    minWidth: 0,
    overflowX: 'auto',
    padding: `${tokens.spacingVerticalXS} ${tokens.spacingHorizontalM}`,
    backgroundColor: tokens.colorNeutralBackground1,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    borderRadius: radius.surface,
    boxShadow: tokens.shadow4,
  },
  table: { minWidth: '640px' },
  // On a narrow screen each row is a small card: its first cell the title, the
  // rest flowing under it, each with the name of its column (data-label).
  stack: {
    minWidth: 0,
    display: 'block',
    // Still there for a screen reader, which names each cell by its column.
    '& > [role="rowgroup"]:first-child:not(:only-child)': {
      position: 'absolute',
      width: '1px',
      height: '1px',
      overflow: 'hidden',
      clipPath: 'inset(50%)',
      whiteSpace: 'nowrap',
    },
    '& [role="rowgroup"]': { display: 'block' },
    '& [role="row"]': {
      position: 'relative',
      display: 'flex',
      flexWrap: 'wrap',
      alignItems: 'start',
      columnGap: tokens.spacingHorizontalL,
      rowGap: tokens.spacingVerticalS,
      height: 'auto',
      paddingTop: tokens.spacingVerticalM,
      paddingBottom: tokens.spacingVerticalM,
    },
    '& [role="cell"]': {
      display: 'block',
      flex: '1 1 130px',
      width: 'auto',
      minWidth: 0,
      minHeight: 0,
      height: 'auto',
      padding: 0,
      overflowWrap: 'anywhere',
    },
    '& [role="cell"]:first-child, & [role="cell"][data-wide]': { flexBasis: '100%' },
    // Not shown, but still counted: a screen reader matches cells to columns by their place.
    '& [role="cell"]:empty': { position: 'absolute', width: '1px', height: '1px', overflow: 'hidden', clipPath: 'inset(50%)' },
    '& [role="cell"][data-label]::before': {
      content: 'attr(data-label)',
      display: 'block',
      fontSize: tokens.fontSizeBase200,
      color: tokens.colorNeutralForeground3,
    },
  },
})

type WideTableProps = TableProps & {
  /** Its rows fit a narrow screen by themselves: leave them in columns. */
  readonly columnsFit?: boolean
}

/**
 * A table that keeps its columns readable (#114): on a wide screen in a box it
 * may scroll in, on a narrow one as a list of cards, so that nothing is off to
 * the side.
 */
export function WideTable({ className, columnsFit = false, ...table }: WideTableProps) {
  const styles = useStyles()
  const narrow = useNarrow()
  const stacks = narrow && !columnsFit
  return (
    <div className={styles.scroll}>
      <Table {...table} noNativeElements={stacks} className={mergeClasses(styles.table, className, stacks && styles.stack)} />
    </div>
  )
}
