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
})

/** A table that keeps its columns readable on a narrow screen, where Fluent's squeezes them into each other (#114). */
export function WideTable({ className, ...table }: TableProps) {
  const styles = useStyles()
  // Where the table is wider than its box, the keyboard needs a way to scroll it: a row may hold only text.
  const scrolls = useNarrow()
  const box = scrolls ? { role: 'region', tabIndex: 0, 'aria-label': table['aria-label'] } : {}
  return (
    <div className={styles.scroll} {...box}>
      <Table {...table} className={mergeClasses(styles.table, className)} />
    </div>
  )
}
