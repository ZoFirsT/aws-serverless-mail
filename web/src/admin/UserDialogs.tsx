import { Field, Input, Select } from '@fluentui/react-components'
import { useState } from 'react'
import { useCreateUser, useUpdateUser } from './directoryQueries'
import { FormDialog } from './FormDialog'
import { gibToQuota, quotaToGib } from './format'
import { isLocalPart } from './routes'
import { userPermissions } from './rules'
import type { DirectoryUser, GrantableRole, NewUser, UserChange, UserStatus, Viewer } from './types'

const QUOTA_HINT = 'In GiB; 0 means no limit.'
const QUOTA_INVALID = 'Enter a number of GiB, such as 5, or 0 for no limit.'


function RoleField({ value, onChange }: { readonly value: GrantableRole; readonly onChange: (role: GrantableRole) => void }) {
  return (
    <Field label="Role" hint="Domain admins manage this domain's mailboxes and aliases.">
      <Select value={value} onChange={(_, data) => onChange(data.value as GrantableRole)}>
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
}

export function AddUserDialog({ domain, viewer, onClose }: AddUserDialogProps) {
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
    create.mutate(user, { onSuccess: onClose })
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
        validationMessage={
          invalid === 'local' ? 'Use lowercase letters and digits, joined by single . _ + or -.' : undefined
        }
      >
        <Input value={local} onChange={(_, data) => setLocal(data.value)} contentAfter={`@${domain}`} autoComplete="off" spellCheck={false} />
      </Field>
      <RoleField value={role} onChange={setRole} />
      {viewer.isSuperAdmin && (
        <Field label="Quota (GiB)" hint={`${QUOTA_HINT} Empty gives the default, 5 GiB.`} validationMessage={invalid === 'quota' ? QUOTA_INVALID : undefined}>
          <Input inputMode="decimal" value={quota} onChange={(_, data) => setQuota(data.value)} />
        </Field>
      )}
    </FormDialog>
  )
}

interface EditUserDialogProps {
  readonly domain: string
  readonly viewer: Viewer
  readonly user: DirectoryUser
  readonly onClose: () => void
}

export function EditUserDialog({ domain, viewer, user, onClose }: EditUserDialogProps) {
  const update = useUpdateUser(domain)
  const permissions = userPermissions(viewer, user)
  const initialRole: GrantableRole = user.role === 'DOMAIN_ADMIN' ? 'DOMAIN_ADMIN' : 'USER'
  const initialStatus: UserStatus = user.status ?? 'ACTIVE'
  const initialQuota = quotaToGib(user.quotaBytes)
  const [role, setRole] = useState(initialRole)
  const [status, setStatus] = useState(initialStatus)
  const [quota, setQuota] = useState(initialQuota)
  const [invalidQuota, setInvalidQuota] = useState(false)

  function submit(): void {
    const quotaChanged = permissions.quota && quota.trim() !== initialQuota
    const quotaBytes = quotaChanged ? gibToQuota(quota) : undefined
    if (quotaChanged && quotaBytes === undefined) {
      setInvalidQuota(true)
      return
    }
    setInvalidQuota(false)
    const change: UserChange = {
      ...(permissions.principal && role !== initialRole ? { role } : {}),
      ...(permissions.principal && status !== initialStatus ? { status } : {}),
      ...(quotaBytes !== undefined ? { quotaBytes } : {}),
    }
    if (Object.keys(change).length === 0) {
      onClose()
      return
    }
    const local = user.email.slice(0, user.email.lastIndexOf('@'))
    update.mutate({ local, change }, { onSuccess: onClose })
  }

  return (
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
            <Select value={status} onChange={(_, data) => setStatus(data.value as UserStatus)}>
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
  )
}
