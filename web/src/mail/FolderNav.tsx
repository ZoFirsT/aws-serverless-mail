import { CounterBadge, NavDrawer, NavDrawerBody, NavItem, Skeleton, SkeletonItem, makeStyles } from '@fluentui/react-components'
import {
  Archive20Regular,
  Delete20Regular,
  Document20Regular,
  Folder20Regular,
  Mail20Regular,
  MailWarning20Regular,
  Send20Regular,
} from '@fluentui/react-icons'
import type { ReactElement } from 'react'
import { useFolders } from '../api/queries'
import { handleInAppClick } from '../links'
import { formatRoute } from '../routes'
import { ErrorState } from './ErrorState'
import { folderLabel, useI18n } from '../i18n/useI18n'
import { FOLDERS_BUTTON_ID } from '../shell/foldersButton'
import { useNarrow } from '../shell/useNarrow'
import { ReturnFocus } from '../ui/ReturnFocus'

const useStyles = makeStyles({
  // The mail beside it takes what is left; it does not squeeze the folders.
  nav: { flexShrink: 0 },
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
  readonly onSelect: (folder: string) => void
  /** Over the mail on a narrow screen, the folders close by themselves. */
  readonly onClose: () => void
}

export function FolderNav({ selected, open, onSelect, onClose }: FolderNavProps) {
  const styles = useStyles()
  const narrow = useNarrow()
  const folders = useFolders()
  const { t } = useI18n()
  return (
    // NavDrawer is the navigation landmark itself.
    <NavDrawer
      type={narrow ? 'overlay' : 'inline'}
      className={styles.nav}
      open={open}
      onOpenChange={(_, data) => !data.open && onClose()}
      selectedValue={selected}
      aria-label={t.shell.folders}
    >
        {narrow && <ReturnFocus fallbackId={FOLDERS_BUTTON_ID} />}
        <NavDrawerBody>
          {folders.isPending && (
            <Skeleton aria-label={t.folders.loading}>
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
                  if (narrow) {
                    onClose()
                  }
                })
              }
              icon={ROLE_ICONS[folder.role ?? ''] ?? <Folder20Regular />}
            >
              {folderLabel(t, folder)}
              {folder.unseen > 0 && (
                <CounterBadge count={folder.unseen} size="small" appearance="ghost" aria-label={t.folders.unread(folder.unseen)} />
              )}
            </NavItem>
          ))}
        </NavDrawerBody>
    </NavDrawer>
  )
}
