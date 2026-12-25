import { CounterBadge, NavDrawer, NavDrawerBody, NavDrawerHeader, NavItem, Skeleton, SkeletonItem, makeStyles, tokens } from '@fluentui/react-components'
import {
  Archive20Regular,
  Delete20Regular,
  Document20Regular,
  Folder20Regular,
  Mail20Regular,
  MailWarning20Regular,
  Send20Regular,
} from '@fluentui/react-icons'
import type { ReactElement, ReactNode } from 'react'
import { useFolders } from '../api/queries'
import { handleInAppClick } from '../links'
import { formatRoute } from '../routes'
import { ErrorState } from './ErrorState'
import { folderLabel, useI18n } from '../i18n/useI18n'
import { FOLDERS_BUTTON_ID } from '../shell/foldersButton'
import { ReturnFocus } from '../ui/ReturnFocus'
import { rail, size } from '../design/tokens'

const useStyles = makeStyles({
  // The mail beside it takes what is left; it does not squeeze the folders.
  // Navy in light and dark alike, beside the mail and over it.
  nav: { flexShrink: 0, width: size.folderNav, backgroundColor: rail.background, color: rail.foreground },
  header: { padding: `${tokens.spacingVerticalL} ${tokens.spacingHorizontalM} ${tokens.spacingVerticalM}` },
  body: { padding: `${tokens.spacingVerticalXS} ${tokens.spacingHorizontalS}`, rowGap: '2px' },
  loading: { display: 'grid', gap: tokens.spacingVerticalS, padding: tokens.spacingHorizontalS },
  // Pushed to the row's end, away from the folder's name.
  count: {
    marginLeft: 'auto',
    color: rail.foregroundStrong,
    backgroundColor: rail.count,
    borderTopColor: 'transparent',
    borderRightColor: 'transparent',
    borderBottomColor: 'transparent',
    borderLeftColor: 'transparent',
    fontVariantNumeric: 'tabular-nums',
  },
})

const ROLE_ICONS: Readonly<Record<string, ReactElement>> = {
  inbox: <Mail20Regular />,
  sent: <Send20Regular />,
  drafts: <Document20Regular />,
  junk: <MailWarning20Regular />,
  trash: <Delete20Regular />,
  archive: <Archive20Regular />,
}

interface FolderNavProps {
  readonly selected: string
  readonly open: boolean
  /**
   * Over the mail, not beside it. Given together with open: if this asked for
   * the width itself, it would hear of a change before its parent does, and
   * open over the mail for a moment, taking focus from what the user writes.
   */
  readonly overlay: boolean
  readonly onSelect: (folder: string) => void
  /** Over the mail, the folders close by themselves. */
  readonly onClose: () => void
  /** What stands above the folders, such as the button that starts a message. */
  readonly header?: ReactNode
}

export function FolderNav({ selected, open, overlay, onSelect, onClose, header }: FolderNavProps) {
  const styles = useStyles()
  const folders = useFolders()
  const { t } = useI18n()
  return (
    // NavDrawer is the navigation landmark itself.
    <NavDrawer
      type={overlay ? 'overlay' : 'inline'}
      className={styles.nav}
      open={open}
      onOpenChange={(_, data) => !data.open && onClose()}
      selectedValue={selected}
      aria-label={t.shell.folders}
    >
        {overlay && <ReturnFocus fallbackId={FOLDERS_BUTTON_ID} />}
        {header && <NavDrawerHeader className={styles.header}>{header}</NavDrawerHeader>}
        <NavDrawerBody className={styles.body}>
          {folders.isPending && (
            <Skeleton aria-label={t.folders.loading} className={styles.loading}>
              <SkeletonItem />
              <SkeletonItem />
              <SkeletonItem />
            </Skeleton>
          )}
          {folders.isError && <ErrorState error={folders.error} onRetry={() => void folders.refetch()} />}
          {folders.data?.map((folder) => (
            <NavItem
              key={folder.id}
              value={folder.id}
              href={formatRoute({ folder: folder.id })}
              onClick={(event) =>
                handleInAppClick(event, () => {
                  onSelect(folder.id)
                  if (overlay) {
                    onClose()
                  }
                })
              }
              icon={ROLE_ICONS[folder.role ?? ''] ?? <Folder20Regular />}
            >
              {folderLabel(t, folder)}
              {folder.unseen > 0 && (
                <CounterBadge className={styles.count} count={folder.unseen} size="small" appearance="ghost" aria-label={t.folders.unread(folder.unseen)} />
              )}
            </NavItem>
          ))}
        </NavDrawerBody>
    </NavDrawer>
  )
}
