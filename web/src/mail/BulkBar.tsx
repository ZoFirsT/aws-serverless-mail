import {
  Body1Strong,
  Button,
  makeStyles,
  Menu,
  MenuItem,
  MenuList,
  MenuPopover,
  MenuTrigger,
  MessageBar,
  MessageBarBody,
  Toolbar,
  tokens,
} from '@fluentui/react-components'
import { Delete20Regular, Dismiss20Regular, FolderArrowRight20Regular, MailRead20Regular, MailUnread20Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { useFolders } from '../api/queries'
import { folderLabel, useI18n } from '../i18n/useI18n'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { focusMessageList } from './listFocus'
import { type BulkChange, useBulkActions } from './useBulkActions'
import { errorMessage } from '../api/client'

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
})

interface BulkBarProps {
  readonly folder: string
  /** The checked messages, in list order. */
  readonly uids: readonly number[]
  readonly onSelectAll: () => void
  readonly onClear: () => void
}

/** Actions on the checked messages of a folder (#75). */
export function BulkBar({ folder, uids, onSelectAll, onClear }: BulkBarProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const folders = useFolders()
  const bulk = useBulkActions(folder)
  const [confirming, setConfirming] = useState(false)
  const busy = bulk.isPending

  const run = (change: BulkChange) => {
    bulk.mutate(
      { uids, change },
      {
        onSuccess: () => {
          if (change.action !== 'flags') {
            focusMessageList()
          }
        },
      },
    )
  }

  return (
    <>
      <Toolbar aria-label={t.bulk.toolbar} className={styles.bar} size="small">
        <Body1Strong className={styles.count}>{t.bulk.selected(uids.length)}</Body1Strong>
        <Button appearance="subtle" onClick={onSelectAll} disabledFocusable={busy}>
          {t.bulk.selectAll}
        </Button>
        <Button appearance="subtle" icon={<MailRead20Regular />} disabledFocusable={busy} onClick={() => run({ action: 'flags', seen: true })}>
          {t.message.markRead}
        </Button>
        <Button appearance="subtle" icon={<MailUnread20Regular />} disabledFocusable={busy} onClick={() => run({ action: 'flags', seen: false })}>
          {t.message.markUnread}
        </Button>
        <Menu>
          <MenuTrigger disableButtonEnhancement>
            <Button appearance="subtle" icon={<FolderArrowRight20Regular />} disabled={!folders.data} disabledFocusable={busy}>
              {t.message.moveTo}
            </Button>
          </MenuTrigger>
          <MenuPopover>
            <MenuList>
              {folders.data
                ?.filter((f) => f.id !== folder)
                .map((f) => (
                  <MenuItem key={f.id} onClick={() => run({ action: 'move', to: f.id })}>
                    {folderLabel(t, f)}
                  </MenuItem>
                ))}
            </MenuList>
          </MenuPopover>
        </Menu>
        <Button
          appearance="subtle"
          icon={<Delete20Regular />}
          disabledFocusable={busy}
          onClick={() => (folder === TRASH ? setConfirming(true) : run({ action: 'delete' }))}
        >
          {folder === TRASH ? t.message.deleteForever : t.message.delete}
        </Button>
        <Button appearance="subtle" icon={<Dismiss20Regular />} onClick={onClear} disabledFocusable={busy}>
          {t.bulk.clear}
        </Button>
      </Toolbar>
      {bulk.data && bulk.data.failed.length > 0 && (
        <MessageBar intent="warning">
          <MessageBarBody>{t.bulk.failed(bulk.data.failed.length)}</MessageBarBody>
        </MessageBar>
      )}
      {bulk.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(bulk.error)}</MessageBarBody>
        </MessageBar>
      )}
      <ConfirmDialog
        open={confirming}
        title={t.bulk.deleteForeverTitle(uids.length)}
        confirmLabel={t.message.deleteForever}
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          run({ action: 'delete' })
        }}
      >
        {t.message.confirmDeleteBody}
      </ConfirmDialog>
    </>
  )
}
