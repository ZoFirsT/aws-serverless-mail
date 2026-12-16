import { Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle, makeStyles, tokens } from '@fluentui/react-components'

const useStyles = makeStyles({
  table: { borderCollapse: 'collapse', width: '100%' },
  head: { textAlign: 'start', paddingBottom: tokens.spacingVerticalXS, fontWeight: tokens.fontWeightSemibold },
  key: { padding: `${tokens.spacingVerticalXS} ${tokens.spacingHorizontalM} ${tokens.spacingVerticalXS} 0`, whiteSpace: 'nowrap' },
  kbd: {
    fontFamily: tokens.fontFamilyMonospace,
    padding: `0 ${tokens.spacingHorizontalXS}`,
    border: `1px solid ${tokens.colorNeutralStroke1}`,
    borderRadius: tokens.borderRadiusSmall,
    backgroundColor: tokens.colorNeutralBackground3,
  },
})

const SHORTCUTS: readonly [readonly string[], string][] = [
  [['/'], 'Search this folder'],
  [['c'], 'Write a new message'],
  [['g', 'i'], 'Go to Inbox'],
  [['g', 's'], 'Go to Sent'],
  [['g', 'd'], 'Go to Drafts'],
  [['?'], 'Show these shortcuts'],
]

/** The keyboard shortcuts of the mail page (#23). */
export function ShortcutsDialog({ open, onClose }: { readonly open: boolean; readonly onClose: () => void }) {
  const styles = useStyles()
  return (
    <Dialog open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <DialogSurface>
        <DialogBody>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
          <DialogContent>
            <table className={styles.table} aria-label="Shortcuts">
              <thead>
                <tr>
                  <th className={styles.head}>Keys</th>
                  <th className={styles.head}>Action</th>
                </tr>
              </thead>
              <tbody>
                {SHORTCUTS.map(([keys, what]) => (
                  <tr key={what}>
                    <td className={styles.key}>
                      {keys.map((key, i) => (
                        <span key={key}>
                          {i > 0 && ' then '}
                          <kbd className={styles.kbd}>{key}</kbd>
                        </span>
                      ))}
                    </td>
                    <td>{what}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <p>You can turn the shortcuts off in your account menu.</p>
          </DialogContent>
          <DialogActions>
            <Button appearance="primary" onClick={onClose}>
              Close
            </Button>
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  )
}
