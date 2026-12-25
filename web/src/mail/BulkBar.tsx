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
  Tooltip,
  tokens,
} from '@fluentui/react-components'
import { Delete20Regular, Dismiss20Regular, FolderArrowRight20Regular, MailRead20Regular, MailUnread20Regular, SelectAllOn20Regular } from '@fluentui/react-icons'
import { type ReactElement, useState } from 'react'
import { useFolders, useMyAddresses } from '../api/queries'
import type { MessageSummary } from '../api/types'
import { folderLabel, useI18n } from '../i18n/useI18n'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { moveTargets } from './moveTargets'
import type { BulkChange } from './useBulkActions'

const TRASH = 'trash'

const useStyles = makeStyles({
  // Its first button stands over the column of the rows' boxes.
  bar: {
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    gap: tokens.spacingHorizontalXS,
    minHeight: '36px',
    padding: `0 ${tokens.spacingHorizontalM}`,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  count: { marginRight: tokens.spacingHorizontalS },
})

interface SelectionProps {
  readonly folder: string
  readonly selected: readonly MessageSummary[]
  readonly busy: boolean
  readonly onRun: (change: BulkChange) => void
  readonly onClear: () => void
}

interface BulkBarProps extends SelectionProps {
  readonly onSelectAll: () => void
}

/**
 * The actions on the checked messages of a folder (#75); the folder runs them,
 * and tells a screen reader the count. It is there with nothing checked too:
 * coming with the first tick, it pushed the rows down under the pointer (#114).
 */
export function BulkBar({ onSelectAll, ...selection }: BulkBarProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const { selected, busy } = selection
  return (
    <Toolbar aria-label={t.bulk.toolbar} className={styles.bar} size="small">
      {selected.length > 0 && <Body1Strong className={styles.count}>{t.bulk.selected(selected.length)}</Body1Strong>}
      <BarAction label={t.bulk.selectAll} icon={<SelectAllOn20Regular />} busy={busy} onClick={onSelectAll} />
      {selected.length > 0 && <SelectionActions {...selection} />}
      {busy && <Spinner size="tiny" label={t.bulk.working} />}
    </Toolbar>
  )
}

interface BarActionProps {
  readonly label: string
  readonly icon: ReactElement
  readonly busy: boolean
  readonly onClick: () => void
}

/** Icons only: with words, the bar takes four lines of the narrow list. */
function BarAction({ label, icon, busy, onClick }: BarActionProps) {
  return (
    <Tooltip content={label} relationship="label">
      <Button appearance="subtle" icon={icon} disabledFocusable={busy} onClick={onClick} />
    </Tooltip>
  )
}

/** What can be done with the checked messages. On its own, so the folders and my addresses are asked for only then. */
function SelectionActions({ folder, selected, busy, onRun, onClear }: SelectionProps) {
  const { t } = useI18n()
  const folders = useFolders()
  const mine = useMyAddresses()
  const [confirming, setConfirming] = useState(false)
  const inTrash = folder === TRASH
  return (
    <>
      <BarAction label={t.message.markRead} icon={<MailRead20Regular />} busy={busy} onClick={() => onRun({ action: 'flags', seen: true })} />
      <BarAction label={t.message.markUnread} icon={<MailUnread20Regular />} busy={busy} onClick={() => onRun({ action: 'flags', seen: false })} />
      <Menu>
        <MenuTrigger disableButtonEnhancement>
          <Tooltip content={t.message.moveTo} relationship="label">
            <Button appearance="subtle" icon={<FolderArrowRight20Regular />} disabledFocusable={busy || !folders.data} />
          </Tooltip>
        </MenuTrigger>
        <MenuPopover>
          <MenuList>
            {moveTargets(folders.data ?? [], folder, selected, mine).map((f) => (
              <MenuItem key={f.id} onClick={() => onRun({ action: 'move', to: f.id })}>
                {folderLabel(t, f)}
              </MenuItem>
            ))}
          </MenuList>
        </MenuPopover>
      </Menu>
      <BarAction
        label={inTrash ? t.message.deleteForever : t.message.delete}
        icon={<Delete20Regular />}
        busy={busy}
        onClick={() => (inTrash ? setConfirming(true) : onRun({ action: 'delete' }))}
      />
      <BarAction label={t.bulk.clear} icon={<Dismiss20Regular />} busy={busy} onClick={onClear} />
      <ConfirmDialog
        open={confirming}
        title={t.bulk.deleteForeverTitle(selected.length)}
        destructive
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
