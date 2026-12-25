import { Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle, makeStyles, tokens } from '@fluentui/react-components'
import { useI18n } from '../i18n/useI18n'
import type { Messages } from '../i18n/messages'
import { ReturnFocus } from '../ui/ReturnFocus'

const useStyles = makeStyles({
  table: { borderCollapse: 'collapse', width: '100%' },
  head: {
    textAlign: 'start',
    paddingBottom: tokens.spacingVerticalS,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightMedium,
    color: tokens.colorNeutralForeground3,
  },
  row: { borderTop: `1px solid ${tokens.colorNeutralStroke2}` },
  key: { padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalM} ${tokens.spacingVerticalS} 0`, whiteSpace: 'nowrap' },
  kbd: {
    display: 'inline-block',
    minWidth: '22px',
    textAlign: 'center',
    fontFamily: tokens.fontFamilyMonospace,
    padding: `0 ${tokens.spacingHorizontalXS}`,
    border: `1px solid ${tokens.colorNeutralStroke1}`,
    borderBottomWidth: '2px',
    borderRadius: tokens.borderRadiusSmall,
    backgroundColor: tokens.colorNeutralBackground2,
  },
})

const SHORTCUTS: readonly [readonly string[], keyof Messages['shortcuts']][] = [
  [['/'], 'search'],
  [['c'], 'compose'],
  [['g', 'i'], 'inbox'],
  [['g', 's'], 'sent'],
  [['g', 'd'], 'drafts'],
  [['x'], 'select'],
  [['?'], 'help'],
]

/** The keyboard shortcuts of the mail page (#23). */
export function ShortcutsDialog({ open, onClose }: { readonly open: boolean; readonly onClose: () => void }) {
  const styles = useStyles()
  const { t } = useI18n()
  return (
    <Dialog open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <DialogSurface>
        <ReturnFocus />
        <DialogBody>
          <DialogTitle>{t.shortcuts.title}</DialogTitle>
          <DialogContent>
            <table className={styles.table} aria-label={t.shortcuts.table}>
              <thead>
                <tr>
                  <th className={styles.head}>{t.shortcuts.keys}</th>
                  <th className={styles.head}>{t.shortcuts.action}</th>
                </tr>
              </thead>
              <tbody>
                {SHORTCUTS.map(([keys, what]) => (
                  <tr key={keys.join('')} className={styles.row}>
                    <td className={styles.key}>
                      {keys.map((key, i) => (
                        <span key={key}>
                          {i > 0 && ` ${t.shortcuts.then} `}
                          <kbd className={styles.kbd}>{key}</kbd>
                        </span>
                      ))}
                    </td>
                    <td>{t.shortcuts[what]}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <p>{t.shortcuts.turnOff}</p>
          </DialogContent>
          <DialogActions>
            <Button appearance="primary" onClick={onClose}>
              {t.common.close}
            </Button>
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  )
}
