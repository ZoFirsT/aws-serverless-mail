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
import { formatRoute } from '../routes'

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
  return (
    <nav aria-label="Folders">
      <NavDrawer type="inline" open={open} selectedValue={selected}>
        <NavDrawerBody>
          {folders.isPending && (
            <Skeleton aria-label="Loading folders">
              <SkeletonItem />
              <SkeletonItem />
            </Skeleton>
          )}
          {folders.data?.map((folder) => (
            <NavItem
              key={folder.id}
              value={folder.id}
              href={formatRoute({ folder: folder.id })}
              onClick={(event) => {
                // A real link, so it can open in a new tab; a plain click stays in the app.
                if (event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey) {
                  event.preventDefault()
                  onSelect(folder.id)
                }
              }}
              icon={ROLE_ICONS[folder.role ?? ''] ?? <Folder20Regular />}
            >
              {folder.name}
              {folder.unseen > 0 && (
                <CounterBadge count={folder.unseen} size="small" appearance="ghost" aria-label={`${folder.unseen} unread`} />
              )}
            </NavItem>
          ))}
        </NavDrawerBody>
      </NavDrawer>
    </nav>
  )
}
