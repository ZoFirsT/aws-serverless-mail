import {
  Badge,
  Body1,
  Button,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Spinner,
  Table,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
} from '@fluentui/react-components'
import { PersonAdd20Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { ErrorState } from '../mail/ErrorState'
import { useUsers } from './directoryQueries'
import { formatUsage } from './format'
import { roleLabel } from './labels'
import { LoadMore } from './LoadMore'
import { userPermissions } from './rules'
import { SuspendedNotice } from './SuspendedNotice'
import { useTabStyles } from './tabStyles'
import type { DirectoryUser, DomainSummary, Viewer } from './types'
import { AddUserDialog, EditUserDialog, InviteUserDialog } from './UserDialogs'

interface UsersTabProps {
  readonly domain: DomainSummary
  readonly viewer: Viewer
}

/** Which dialog is open; a user is named by id, so the dialog always shows the row as listed now. */
type Open = { readonly kind: 'add' } | { readonly kind: 'invite' | 'edit'; readonly userId: string }

export function UsersTab({ domain, viewer }: UsersTabProps) {
  const styles = useTabStyles()
  const users = useUsers(domain.name)
  const [open, setOpen] = useState<Open | undefined>()
  const [notInvited, setNotInvited] = useState<string | undefined>()
  // The API refuses every mailbox and alias change on a suspended domain.
  const canWrite = domain.status !== 'SUSPENDED'
  const rows = users.data?.pages.flatMap((page) => page.items) ?? []
  const target = open && open.kind !== 'add' ? rows.find((u) => u.userId === open.userId) : undefined
  const close = () => setOpen(undefined)

  return (
    <div className={styles.stack}>
      <div className={styles.toolbar}>
        <Body1 className={styles.hint}>Mailboxes on {domain.name}. Each gets a sign-in by email invitation.</Body1>
        {canWrite && (
          <Button appearance="primary" icon={<PersonAdd20Regular />} onClick={() => setOpen({ kind: 'add' })}>
            Add mailbox
          </Button>
        )}
      </div>
      {!canWrite && <SuspendedNotice />}
      {notInvited && (
        <MessageBar intent="warning">
          <MessageBarBody>
            {notInvited} was created, but its sign-in could not be. Use Invite on its row to try again.
          </MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={() => setNotInvited(undefined)}>
              Dismiss
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
      {users.isPending && <Spinner label="Loading mailboxes" />}
      {users.isError && <ErrorState error={users.error} onRetry={() => void users.refetch()} />}
      {users.isSuccess && rows.length === 0 && <Body1 className={styles.muted}>No mailboxes yet.</Body1>}
      {rows.length > 0 && (
        <Table aria-label="Mailboxes" size="small">
          <TableHeader>
            <TableRow>
              <TableHeaderCell>Address</TableHeaderCell>
              <TableHeaderCell>Role</TableHeaderCell>
              <TableHeaderCell>Status</TableHeaderCell>
              <TableHeaderCell>Storage</TableHeaderCell>
              <TableHeaderCell className={styles.actionsCell}>
                <span className={styles.muted}>Actions</span>
              </TableHeaderCell>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((user) => (
              <UserRow
                key={user.userId}
                user={user}
                viewer={viewer}
                canWrite={canWrite}
                onInvite={() => setOpen({ kind: 'invite', userId: user.userId })}
                onEdit={() => setOpen({ kind: 'edit', userId: user.userId })}
              />
            ))}
          </TableBody>
        </Table>
      )}
      <LoadMore hasMore={users.hasNextPage} isLoading={users.isFetchingNextPage} onLoad={() => void users.fetchNextPage()} />
      {open?.kind === 'add' && (
        <AddUserDialog domain={domain.name} viewer={viewer} onClose={close} onInviteFailed={setNotInvited} />
      )}
      {open?.kind === 'invite' && target && <InviteUserDialog domain={domain.name} user={target} onClose={close} />}
      {open?.kind === 'edit' && target && <EditUserDialog domain={domain.name} viewer={viewer} user={target} onClose={close} />}
    </div>
  )
}

interface UserRowProps {
  readonly user: DirectoryUser
  readonly viewer: Viewer
  readonly canWrite: boolean
  readonly onInvite: () => void
  readonly onEdit: () => void
}

function UserRow({ user, viewer, canWrite, onInvite, onEdit }: UserRowProps) {
  const styles = useTabStyles()
  const permissions = userPermissions(viewer, user)
  return (
    <TableRow>
      <TableCell className={styles.wrap}>{user.email}</TableCell>
      <TableCell>{user.role ? roleLabel(user.role) : <span className={styles.muted}>None yet</span>}</TableCell>
      <TableCell>
        <UserStatusBadge user={user} />
      </TableCell>
      <TableCell>{formatUsage(user.usedBytes, user.quotaBytes)}</TableCell>
      <TableCell>
        <div className={styles.actions}>
          {canWrite && !user.signIn && (
            <Button size="small" aria-label={`Invite ${user.email}`} onClick={onInvite}>
              Invite
            </Button>
          )}
          {canWrite && (permissions.principal || permissions.quota) && (
            <Button size="small" aria-label={`Edit ${user.email}`} onClick={onEdit}>
              Edit
            </Button>
          )}
        </div>
      </TableCell>
    </TableRow>
  )
}

function UserStatusBadge({ user }: { readonly user: DirectoryUser }) {
  if (!user.signIn) {
    return (
      <Badge appearance="tint" color="warning">
        Not invited
      </Badge>
    )
  }
  return user.status === 'SUSPENDED' ? (
    <Badge appearance="tint" color="severe">
      Suspended
    </Badge>
  ) : (
    <Badge appearance="tint" color="success">
      Active
    </Badge>
  )
}
