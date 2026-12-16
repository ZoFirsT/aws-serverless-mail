import {
  Body1Strong,
  Button,
  makeStyles,
  Menu,
  MenuItem,
  MenuList,
  MenuPopover,
  MenuTrigger,
  Spinner,
  Toolbar,
  tokens,
} from '@fluentui/react-components'
import { Delete20Regular, Dismiss20Regular, FolderArrowRight20Regular, MailRead20Regular, MailUnread20Regular, SelectAllOn20Regular } from '@fluentui/react-icons'
import { type ReactElement, useState } from 'react'
import { useFolders } from '../api/queries'
import { folderLabel, useI18n } from '../i18n/useI18n'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import type { BulkChange } from './useBulkActions'

const TRASH = 'trash'

const useStyles = makeStyles({
  bar: {
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    gap: tokens.spacingHorizontalXS,
    padding: `0 ${tokens.spacingHorizontalM}`,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  count: { marginRight: tokens.spacingHorizontalS },
  // On a narrow screen the buttons show their icons only; their names stay.
  label: { '@media (max-width: 640px)': { display: 'none' } },
})

interface BulkBarProps {
  readonly folder: string
  readonly count: number
  readonly busy: boolean
  readonly onRun: (change: BulkChange) => void
  readonly onSelectAll: () => void
  readonly onClear: () => void
}

/** The actions on the checked messages of a folder (#75); the folder runs them. */
export function BulkBar({ folder, count, busy, onRun, onSelectAll, onClear }: BulkBarProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const folders = useFolders()
  const [confirming, setConfirming] = useState(false)
  const inTrash = folder === TRASH

  const action = (label: string, icon: ReactElement, onClick: () => void) => (
    <Button appearance="subtle" aria-label={label} icon={icon} disabledFocusable={busy} onClick={onClick}>
      <span className={styles.label}>{label}</span>
    </Button>
  )

  return (
    <>
      <Toolbar aria-label={t.bulk.toolbar} className={styles.bar} size="small">
        <Body1Strong className={styles.count} aria-live="polite">
          {t.bulk.selected(count)}
        </Body1Strong>
        {action(t.bulk.selectAll, <SelectAllOn20Regular />, onSelectAll)}
        {action(t.message.markRead, <MailRead20Regular />, () => onRun({ action: 'flags', seen: true }))}
        {action(t.message.markUnread, <MailUnread20Regular />, () => onRun({ action: 'flags', seen: false }))}
        <Menu>
          <MenuTrigger disableButtonEnhancement>
            <Button appearance="subtle" aria-label={t.message.moveTo} icon={<FolderArrowRight20Regular />} disabled={!folders.data} disabledFocusable={busy}>
              <span className={styles.label}>{t.message.moveTo}</span>
            </Button>
          </MenuTrigger>
          <MenuPopover>
            <MenuList>
              {folders.data
                ?.filter((f) => f.id !== folder)
                .map((f) => (
                  <MenuItem key={f.id} onClick={() => onRun({ action: 'move', to: f.id })}>
                    {folderLabel(t, f)}
                  </MenuItem>
                ))}
            </MenuList>
          </MenuPopover>
        </Menu>
        {action(inTrash ? t.message.deleteForever : t.message.delete, <Delete20Regular />, () =>
          inTrash ? setConfirming(true) : onRun({ action: 'delete' }),
        )}
        {action(t.bulk.clear, <Dismiss20Regular />, onClear)}
        {busy && <Spinner size="tiny" label={t.bulk.working} />}
      </Toolbar>
      <ConfirmDialog
        open={confirming}
        title={t.bulk.deleteForeverTitle(count)}
        confirmLabel={t.message.deleteForever}
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          onRun({ action: 'delete' })
        }}
      >
        {t.message.confirmDeleteBody}
      </ConfirmDialog>
    </>
  )
}
