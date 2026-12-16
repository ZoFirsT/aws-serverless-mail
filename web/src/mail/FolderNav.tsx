import { CounterBadge, NavDrawer, NavDrawerBody, NavItem, Skeleton, SkeletonItem } from '@fluentui/react-components'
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
}

export function FolderNav({ selected, open, onSelect }: FolderNavProps) {
  const folders = useFolders()
  const { t } = useI18n()
  return (
    // NavDrawer is the navigation landmark itself.
    <NavDrawer type="inline" open={open} selectedValue={selected} aria-label={t.shell.folders}>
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
              onClick={(event) => handleInAppClick(event, () => onSelect(folder.id))}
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
