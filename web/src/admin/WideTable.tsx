import { Table, type TableProps, makeStyles, mergeClasses } from '@fluentui/react-components'

const useStyles = makeStyles({
  // The table scrolls in its own box, not the page. minWidth: in a grid, the box would grow with the table.
  scroll: { minWidth: 0, overflowX: 'auto' },
  table: { minWidth: '640px' },
})

/** A table that keeps its columns readable on a narrow screen, where Fluent's squeezes them into each other (#114). */
export function WideTable({ className, ...table }: TableProps) {
  const styles = useStyles()
  return (
    <div className={styles.scroll}>
      <Table {...table} className={mergeClasses(styles.table, className)} />
    </div>
  )
}
