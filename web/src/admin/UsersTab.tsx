import {
  Body1,
  Button,
  Menu,
  MenuItem,
  MenuList,
  MenuPopover,
  MenuTrigger,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Spinner,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
} from '@fluentui/react-components'
import { Delete20Regular, MoreHorizontal20Regular, PersonAdd20Regular } from '@fluentui/react-icons'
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
import { CredentialDialog, type Credential } from './CredentialDialog'
import { DeleteMailboxDialog } from './DeleteMailboxDialog'
import { DeletionNotice } from './DeletionNotice'
import { ResetSignInDialog } from './ResetSignInDialog'
import { type MailboxDeletion, useMailboxDeletion } from './useMailboxDeletion'
import { AddUserDialog, EditUserDialog, InviteUserDialog } from './UserDialogs'
import { useI18n } from '../i18n/useI18n'
import { WideTable } from './WideTable'
import { StatusIndicator } from '../ui/StatusIndicator'
import { People48Regular } from '@fluentui/react-icons'
import { EmptyState } from '../ui/EmptyState'

interface UsersTabProps {
  readonly domain: DomainSummary
  readonly viewer: Viewer
}

/** Which dialog is open; a user is named by id, so the dialog always shows the row as listed now. */
type Open = { readonly kind: 'add' } | { readonly kind: 'invite' | 'edit' | 'suspend' | 'reset'; readonly userId: string }

const ADD_BUTTON_ID = 'admin-add-mailbox'

function resetButtonId(userId: string): string {
  return `admin-reset-${userId}`
}

function moreButtonId(userId: string): string {
  return `admin-more-${userId}`
}

export function UsersTab({ domain, viewer }: UsersTabProps) {
  const { t } = useI18n()
  const styles = useTabStyles()
  const users = useUsers(domain.name)
  const [open, setOpen] = useState<Open | undefined>()
  const [notInvited, setNotInvited] = useState<string | undefined>()
  const [credential, setCredential] = useState<(Credential & { readonly returnFocusId: string }) | undefined>()
  const [totpResetFor, setTotpResetFor] = useState<string | undefined>()
  const deletion = useMailboxDeletion(domain.name)
  // The API refuses every mailbox and alias change on a suspended domain.
  const canWrite = domain.status !== 'SUSPENDED'
  const rows = users.data?.pages.flatMap((page) => page.items) ?? []
  const target = open && open.kind !== 'add' ? rows.find((u) => u.userId === open.userId) : undefined
  const close = () => setOpen(undefined)
  // The row's Invite button is gone once the mailbox has a sign-in, so focus goes to Add.
  const showNewSignIn = (created: Credential) => setCredential({ ...created, returnFocusId: ADD_BUTTON_ID })

  return (
    <div className={styles.stack}>
      <div className={styles.toolbar}>
        <Body1 className={styles.hint}>{t.admin.users.hint(domain.name)}</Body1>
        {canWrite && (
          <Button id={ADD_BUTTON_ID} appearance="primary" icon={<PersonAdd20Regular />} onClick={() => setOpen({ kind: 'add' })}>
            {t.admin.users.add}
          </Button>
        )}
      </div>
      {!canWrite && <SuspendedNotice />}
      {notInvited && (
        <MessageBar intent="warning">
          <MessageBarBody>
            {t.admin.users.signInNotCreated(notInvited)}
          </MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={() => setNotInvited(undefined)}>
              {t.admin.dismiss}
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
      {totpResetFor && (
        <MessageBar intent="success">
          <MessageBarBody>{t.admin.users.reset.totpDone(totpResetFor)}</MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={() => setTotpResetFor(undefined)}>
              {t.admin.dismiss}
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
      <DeletionNotice deletion={deletion} />
      {users.isPending && <Spinner label={t.admin.users.loading} />}
      {users.isError && <ErrorState error={users.error} onRetry={() => void users.refetch()} />}
      {users.isSuccess && rows.length === 0 && <EmptyState icon={<People48Regular />}>{t.admin.users.none}</EmptyState>}
      {rows.length > 0 && (
        <WideTable aria-label={t.admin.users.table} size="small" className={styles.wideActionsTable}>
          <TableHeader>
            <TableRow>
              <TableHeaderCell>{t.admin.users.address}</TableHeaderCell>
              <TableHeaderCell>{t.admin.users.role}</TableHeaderCell>
              <TableHeaderCell>{t.admin.status}</TableHeaderCell>
              <TableHeaderCell>{t.admin.users.storage}</TableHeaderCell>
              <TableHeaderCell className={styles.wideActionsCell}>
                <span className={styles.muted}>{t.admin.actions}</span>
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
                onReset={() => setOpen({ kind: 'reset', userId: user.userId })}
                onDelete={() => deletion.ask(user)}
              />
            ))}
          </TableBody>
        </WideTable>
      )}
      <LoadMore hasMore={users.hasNextPage} isLoading={users.isFetchingNextPage} onLoad={() => void users.fetchNextPage()} />
      {open?.kind === 'add' && (
        <AddUserDialog domain={domain.name} viewer={viewer} onClose={close} onInviteFailed={setNotInvited} onPassword={showNewSignIn} />
      )}
      {open?.kind === 'invite' && target && (
        <InviteUserDialog domain={domain.name} user={target} onClose={close} onPassword={showNewSignIn} />
      )}
      {open?.kind === 'reset' && target && (
        <ResetSignInDialog
          domain={domain.name}
          user={target}
          onClose={close}
          onPassword={(reset) => setCredential({ ...reset, returnFocusId: resetButtonId(target.userId) })}
          onTotpReset={setTotpResetFor}
        />
      )}
      {credential && (
        <CredentialDialog credential={credential} returnFocusId={credential.returnFocusId} onClose={() => setCredential(undefined)} />
      )}
      {(open?.kind === 'edit' || open?.kind === 'suspend') && target && (
        <EditUserDialog domain={domain.name} viewer={viewer} user={target} suspending={open.kind === 'suspend'} onClose={close} />
      )}
      {deletion.user && (
        <DeleteMailbox domain={domain} viewer={viewer} deletion={deletion} user={deletion.user} onSuspend={(userId) => setOpen({ kind: 'suspend', userId })} />
      )}
    </div>
  )
}

interface DeleteMailboxProps {
  readonly domain: DomainSummary
  readonly viewer: Viewer
  readonly deletion: MailboxDeletion
  readonly user: DirectoryUser
  readonly onSuspend: (userId: string) => void
}

function DeleteMailbox({ domain, viewer, deletion, user, onSuspend }: DeleteMailboxProps) {
  const canSuspend = userPermissions(viewer, user).principal && user.status !== 'SUSPENDED'
  function suspendInstead(): void {
    deletion.cancel()
    // Once this dialog has given focus back to the row, so that the next one can too.
    setTimeout(() => onSuspend(user.userId), 0)
  }
  return (
    <DeleteMailboxDialog
      domain={domain}
      user={user}
      isPending={deletion.isPending}
      error={deletion.error}
      returnFocusId={`${moreButtonId(user.userId)} ${ADD_BUTTON_ID}`}
      onDelete={deletion.run}
      onCancel={deletion.cancel}
      onSuspendInstead={canSuspend ? suspendInstead : undefined}
    />
  )
}

interface UserRowProps {
  readonly user: DirectoryUser
  readonly viewer: Viewer
  readonly canWrite: boolean
  readonly onInvite: () => void
  readonly onEdit: () => void
  readonly onReset: () => void
  readonly onDelete: () => void
}

function UserRow({ user, viewer, canWrite, onInvite, onEdit, onReset, onDelete }: UserRowProps) {
  const { t } = useI18n()
  const styles = useTabStyles()
  const permissions = userPermissions(viewer, user)
  return (
    <TableRow>
      <TableCell className={styles.wrap}>{user.email}</TableCell>
      <TableCell>{user.role ? roleLabel(user.role, t.admin) : <span className={styles.muted}>{t.admin.noneYet}</span>}</TableCell>
      <TableCell>
        <UserStatus user={user} />
      </TableCell>
      <TableCell>{formatUsage(user.usedBytes, user.quotaBytes, t.admin)}</TableCell>
      <TableCell>
        <div className={styles.actions}>
          {canWrite && !user.signIn && (
            <Button size="small" aria-label={t.admin.users.inviteLabel(user.email)} onClick={onInvite}>
              {t.admin.users.invite}
            </Button>
          )}
          {canWrite && permissions.principal && (
            <Button
              id={resetButtonId(user.userId)}
              size="small"
              aria-label={t.admin.users.reset.label(user.email)}
              onClick={onReset}
            >
              {t.admin.users.reset.open}
            </Button>
          )}
          {canWrite && (permissions.principal || permissions.quota) && (
            <Button size="small" aria-label={t.admin.users.editLabel(user.email)} onClick={onEdit}>
              {t.admin.edit}
            </Button>
          )}
          {canWrite && permissions.remove && <MoreActions user={user} onDelete={onDelete} />}
        </div>
      </TableCell>
    </TableRow>
  )
}

/** Deleting is a step away from the everyday buttons, so that a slip of the hand cannot start it. */
function MoreActions({ user, onDelete }: { readonly user: DirectoryUser; readonly onDelete: () => void }) {
  const { t } = useI18n()
  const styles = useTabStyles()
  return (
    <Menu>
      <MenuTrigger disableButtonEnhancement>
        <Button
          id={moreButtonId(user.userId)}
          size="small"
          appearance="subtle"
          icon={<MoreHorizontal20Regular />}
          title={t.admin.users.more}
          aria-label={t.admin.users.moreLabel(user.email)}
        />
      </MenuTrigger>
      <MenuPopover>
        <MenuList>
          <MenuItem className={styles.danger} icon={<Delete20Regular />} onClick={onDelete}>
            {t.admin.users.remove.open}
          </MenuItem>
        </MenuList>
      </MenuPopover>
    </Menu>
  )
}

function UserStatus({ user }: { readonly user: DirectoryUser }) {
  const { t } = useI18n()
  if (!user.signIn) {
    return (
      <StatusIndicator color="warning">
        {t.admin.users.notInvited}
      </StatusIndicator>
    )
  }
  return user.status === 'SUSPENDED' ? (
    <StatusIndicator color="severe">
      {t.admin.statuses.SUSPENDED}
    </StatusIndicator>
  ) : (
    <StatusIndicator color="success">
      {t.admin.statuses.ACTIVE}
    </StatusIndicator>
  )
}
