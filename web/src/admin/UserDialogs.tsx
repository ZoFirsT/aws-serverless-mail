import { Field, Input, Select } from '@fluentui/react-components'
import { useState } from 'react'
import { ApiError } from '../api/client'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useCreateUser, useInviteUser, useUpdateUser } from './directoryQueries'
import { FormDialog } from './FormDialog'
import { gibToQuota, quotaToGib, sameQuota } from './format'
import { isLocalPart } from './routes'
import { isDrastic, localOf, parseRole, parseStatus, userPermissions } from './rules'
import type { DirectoryUser, GrantableRole, NewUser, UserChange, UserStatus, Viewer } from './types'

const QUOTA_HINT = 'In GiB; 0 means no limit.'
const QUOTA_INVALID = 'Enter a number of GiB, such as 5, or 0 for no limit.'
const LOCAL_INVALID = 'Use lowercase letters and digits, joined by single . _ + or -.'

function RoleField({ value, onChange }: { readonly value: GrantableRole; readonly onChange: (role: GrantableRole) => void }) {
  return (
    <Field label="Role" hint="Domain admins manage this domain's mailboxes and aliases.">
      <Select value={value} onChange={(_, data) => onChange(parseRole(data.value))}>
        <option value="USER">User</option>
        <option value="DOMAIN_ADMIN">Domain admin</option>
      </Select>
    </Field>
  )
}

interface AddUserDialogProps {
  readonly domain: string
  readonly viewer: Viewer
  readonly onClose: () => void
  /** The mailbox was made but its sign-in was not: the dialog closes and the tab says what to do. */
  readonly onInviteFailed: (email: string) => void
}

export function AddUserDialog({ domain, viewer, onClose, onInviteFailed }: AddUserDialogProps) {
  const create = useCreateUser(domain)
  const [local, setLocal] = useState('')
  const [role, setRole] = useState<GrantableRole>('USER')
  const [quota, setQuota] = useState('')
  const [invalid, setInvalid] = useState<'local' | 'quota' | undefined>()

  function submit(): void {
    const name = local.trim().toLowerCase()
    const quotaBytes = quota.trim() === '' ? undefined : gibToQuota(quota)
    if (!isLocalPart(name)) {
      setInvalid('local')
      return
    }
    if (quota.trim() !== '' && quotaBytes === undefined) {
      setInvalid('quota')
      return
    }
    setInvalid(undefined)
    const user: NewUser = quotaBytes === undefined ? { local: name, role } : { local: name, role, quotaBytes }
    create.mutate(user, {
      onSuccess: onClose,
      onError: (error) => {
        if (error instanceof ApiError && error.code === 'invite_failed') {
          onInviteFailed(`${name}@${domain}`)
          onClose()
        }
      },
    })
  }

  return (
    <FormDialog
      title="Add mailbox"
      submitLabel="Add"
      pendingLabel="Adding"
      isPending={create.isPending}
      error={create.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label="Name"
        hint="The new user gets an email invitation with a temporary password."
        validationMessage={invalid === 'local' ? LOCAL_INVALID : undefined}
      >
        <Input value={local} onChange={(_, data) => setLocal(data.value)} contentAfter={`@${domain}`} autoComplete="off" spellCheck={false} />
      </Field>
      <RoleField value={role} onChange={setRole} />
      {viewer.isSuperAdmin && (
        <Field
          label="Quota (GiB)"
          hint={`${QUOTA_HINT} Empty gives the default, 5 GiB.`}
          validationMessage={invalid === 'quota' ? QUOTA_INVALID : undefined}
        >
          <Input inputMode="decimal" value={quota} onChange={(_, data) => setQuota(data.value)} />
        </Field>
      )}
    </FormDialog>
  )
}

interface InviteUserDialogProps {
  readonly domain: string
  readonly user: DirectoryUser
  readonly onClose: () => void
}

/** Creates the sign-in a mailbox lacks, with the role it should have. */
export function InviteUserDialog({ domain, user, onClose }: InviteUserDialogProps) {
  const invite = useInviteUser(domain)
  const [role, setRole] = useState<GrantableRole>('USER')
  return (
    <FormDialog
      title={`Invite ${user.email}`}
      submitLabel="Send invitation"
      pendingLabel="Sending"
      isPending={invite.isPending}
      error={invite.error}
      onSubmit={() => invite.mutate({ local: localOf(user.email), role }, { onSuccess: onClose })}
      onClose={onClose}
    >
      <RoleField value={role} onChange={setRole} />
    </FormDialog>
  )
}

interface EditUserDialogProps {
  readonly domain: string
  readonly viewer: Viewer
  /** The row as the list now shows it, so a failed save is compared with what the API holds. */
  readonly user: DirectoryUser
  readonly onClose: () => void
}

export function EditUserDialog({ domain, viewer, user, onClose }: EditUserDialogProps) {
  const update = useUpdateUser(domain)
  const permissions = userPermissions(viewer, user)
  const currentRole = parseRole(user.role ?? 'USER')
  const currentStatus: UserStatus = user.status ?? 'ACTIVE'
  const [role, setRole] = useState(currentRole)
  const [status, setStatus] = useState(currentStatus)
  const [quota, setQuota] = useState(() => quotaToGib(user.quotaBytes))
  const [invalidQuota, setInvalidQuota] = useState(false)
  const [confirming, setConfirming] = useState<UserChange | undefined>()

  function save(change: UserChange): void {
    update.mutate({ local: localOf(user.email), change }, { onSuccess: onClose })
  }

  function submit(): void {
    const quotaChanged = permissions.quota && !sameQuota(quota, user.quotaBytes)
    const quotaBytes = quotaChanged ? gibToQuota(quota) : undefined
    if (quotaChanged && quotaBytes === undefined) {
      setInvalidQuota(true)
      return
    }
    setInvalidQuota(false)
    const change: UserChange = {
      ...(permissions.principal && role !== currentRole ? { role } : {}),
      ...(permissions.principal && status !== currentStatus ? { status } : {}),
      ...(quotaBytes !== undefined ? { quotaBytes } : {}),
    }
    if (Object.keys(change).length === 0) {
      onClose()
    } else if (isDrastic(user, change)) {
      setConfirming(change)
    } else {
      save(change)
    }
  }

  return (
    <>
      <FormDialog
        title={`Edit ${user.email}`}
        submitLabel="Save"
        pendingLabel="Saving"
        isPending={update.isPending}
        error={update.error}
        onSubmit={submit}
        onClose={onClose}
      >
        {permissions.principal && (
          <>
            <RoleField value={role} onChange={setRole} />
            <Field label="Status" hint="Suspending also signs the user out everywhere.">
              <Select value={status} onChange={(_, data) => setStatus(parseStatus(data.value))}>
                <option value="ACTIVE">Active</option>
                <option value="SUSPENDED">Suspended</option>
              </Select>
            </Field>
          </>
        )}
        {permissions.quota && (
          <Field label="Quota (GiB)" hint={QUOTA_HINT} validationMessage={invalidQuota ? QUOTA_INVALID : undefined}>
            <Input inputMode="decimal" value={quota} onChange={(_, data) => setQuota(data.value)} />
          </Field>
        )}
      </FormDialog>
      <ConfirmDialog
        open={confirming !== undefined}
        title={confirming?.status === 'SUSPENDED' ? `Suspend ${user.email}?` : `Make ${user.email} a user?`}
        confirmLabel={confirming?.status === 'SUSPENDED' ? 'Suspend' : 'Change role'}
        onCancel={() => setConfirming(undefined)}
        onConfirm={() => {
          if (confirming) {
            save(confirming)
          }
          setConfirming(undefined)
        }}
      >
        {confirming?.status === 'SUSPENDED'
          ? 'They are signed out everywhere and cannot sign in until you make them active again.'
          : 'They can no longer manage the domain.'}
      </ConfirmDialog>
    </>
  )
}
