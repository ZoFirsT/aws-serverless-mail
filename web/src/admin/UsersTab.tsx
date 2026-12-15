import {
  Badge,
  Body1,
  Button,
  MessageBar,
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
import { useInviteUser, useUsers } from './directoryQueries'
import { formatUsage } from './format'
import { adminErrorMessage, roleLabel } from './labels'
import { LoadMore } from './LoadMore'
import { useTabStyles } from './tabStyles'
import type { DirectoryUser, DomainSummary, Viewer } from './types'
import { userPermissions } from './rules'
import { AddUserDialog, EditUserDialog } from './UserDialogs'

interface UsersTabProps {
  readonly domain: DomainSummary
  readonly viewer: Viewer
}

export function UsersTab({ domain, viewer }: UsersTabProps) {
  const styles = useTabStyles()
  const users = useUsers(domain.name)
  const invite = useInviteUser(domain.name)
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState<DirectoryUser | undefined>()
  // The API refuses every mailbox and alias change on a suspended domain.
  const canWrite = domain.status !== 'SUSPENDED'
  const rows = users.data?.pages.flatMap((page) => page.items) ?? []

  return (
    <div className={styles.stack}>
      <div className={styles.toolbar}>
        <Body1 className={styles.hint}>Mailboxes on {domain.name}. Each gets a sign-in by email invitation.</Body1>
        {canWrite && (
          <Button appearance="primary" icon={<PersonAdd20Regular />} onClick={() => setAdding(true)}>
            Add mailbox
          </Button>
        )}
      </div>
      {!canWrite && <SuspendedNotice />}
      {invite.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{adminErrorMessage(invite.error)}</MessageBarBody>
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
            {rows.map((user) => {
              const permissions = userPermissions(viewer, user)
              const local = user.email.slice(0, user.email.lastIndexOf('@'))
              return (
                <TableRow key={user.userId}>
                  <TableCell className={styles.wrap}>{user.email}</TableCell>
                  <TableCell>{user.role ? roleLabel(user.role) : <span className={styles.muted}>None yet</span>}</TableCell>
                  <TableCell>
                    <UserStatusBadge user={user} />
                  </TableCell>
                  <TableCell>{formatUsage(user.usedBytes, user.quotaBytes)}</TableCell>
                  <TableCell>
                    <div className={styles.actions}>
                      {canWrite && !user.signIn && (
                        <Button
                          size="small"
                          aria-label={`Invite ${user.email}`}
                          disabled={invite.isPending}
                          onClick={() => invite.mutate(local)}
                        >
                          Invite
                        </Button>
                      )}
                      {canWrite && (permissions.principal || permissions.quota) && (
                        <Button size="small" aria-label={`Edit ${user.email}`} onClick={() => setEditing(user)}>
                          Edit
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      )}
      <LoadMore hasMore={users.hasNextPage} isLoading={users.isFetchingNextPage} onLoad={() => void users.fetchNextPage()} />
      {adding && <AddUserDialog domain={domain.name} viewer={viewer} onClose={() => setAdding(false)} />}
      {editing && <EditUserDialog domain={domain.name} viewer={viewer} user={editing} onClose={() => setEditing(undefined)} />}
    </div>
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

export function SuspendedNotice() {
  return (
    <MessageBar intent="warning">
      <MessageBarBody>The domain is suspended. Lift the suspension to change mailboxes and aliases.</MessageBarBody>
    </MessageBar>
  )
}
