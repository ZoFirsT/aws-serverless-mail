import { Field, Input, Select } from '@fluentui/react-components'
import { useState } from 'react'
import { useTabStyles } from './tabStyles'
import type { Credential } from './CredentialDialog'
import { ApiError } from '../api/client'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useCreateUser, useInviteUser, useUpdateUser } from './directoryQueries'
import { FormDialog } from './FormDialog'
import { gibToQuota, quotaToGib, sameQuota } from './format'
import { isLocalPart } from './routes'
import { isDrastic, localOf, parseRole, parseStatus, userPermissions } from './rules'
import type { DirectoryUser, GrantableRole, NewUser, UserChange, UserStatus, Viewer } from './types'
import { useI18n } from '../i18n/useI18n'


function RoleField({ value, onChange }: { readonly value: GrantableRole; readonly onChange: (role: GrantableRole) => void }) {
  const { t } = useI18n()
  return (
    <Field label={t.admin.users.role} hint={t.admin.users.roleHint}>
      <Select value={value} onChange={(_, data) => onChange(parseRole(data.value))}>
        <option value="USER">{t.admin.roles.USER}</option>
        <option value="DOMAIN_ADMIN">{t.admin.roles.DOMAIN_ADMIN}</option>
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
  /** The new sign-in's temporary password, to show once. */
  readonly onPassword: (credential: Credential) => void
}

export function AddUserDialog({ domain, viewer, onClose, onInviteFailed, onPassword }: AddUserDialogProps) {
  const { t } = useI18n()
  const styles = useTabStyles()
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
      onSuccess: (created) => {
        onClose()
        onPassword({ email: created.email, password: created.temporaryPassword })
      },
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
      title={t.admin.users.add}
      submitLabel={t.admin.add}
      pendingLabel={t.admin.adding}
      isPending={create.isPending}
      error={create.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label={t.admin.users.name}
        hint={t.admin.users.nameHint}
        validationMessage={invalid === 'local' ? t.admin.aliases.localInvalid : undefined}
      >
        <Input value={local} onChange={(_, data) => setLocal(data.value)} contentAfter={{ children: `@${domain}`, className: styles.suffix, title: `@${domain}` }} autoComplete="off" spellCheck={false} />
      </Field>
      <RoleField value={role} onChange={setRole} />
      {viewer.isSuperAdmin && (
        <Field
          label={t.admin.users.quota}
          hint={t.admin.users.quotaDefault}
          validationMessage={invalid === 'quota' ? t.admin.users.quotaInvalid : undefined}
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
  readonly onPassword: (credential: Credential) => void
}

/** Creates the sign-in a mailbox lacks, with the role it should have. */
export function InviteUserDialog({ domain, user, onClose, onPassword }: InviteUserDialogProps) {
  const { t } = useI18n()
  const invite = useInviteUser(domain)
  const [role, setRole] = useState<GrantableRole>('USER')
  return (
    <FormDialog
      title={t.admin.users.inviteTitle(user.email)}
      submitLabel={t.admin.users.createSignIn}
      pendingLabel={t.admin.users.creatingSignIn}
      isPending={invite.isPending}
      error={invite.error}
      onSubmit={() =>
        invite.mutate(
          { local: localOf(user.email), role },
          {
            onSuccess: (invited) => {
              onClose()
              onPassword({ email: invited.email, password: invited.temporaryPassword })
            },
          },
        )
      }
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
  /** Opens with Suspended chosen, for an admin who came to suspend. */
  readonly suspending?: boolean
  readonly onClose: () => void
  /** The row's menu button: the menu item that opened this is gone once it closes. */
  readonly returnFocusId: string
}

export function EditUserDialog({ domain, viewer, user, suspending = false, returnFocusId, onClose }: EditUserDialogProps) {
  const { t } = useI18n()
  const update = useUpdateUser(domain)
  const permissions = userPermissions(viewer, user)
  const currentRole = parseRole(user.role ?? 'USER')
  const currentStatus: UserStatus = user.status ?? 'ACTIVE'
  const [role, setRole] = useState(currentRole)
  const [status, setStatus] = useState<UserStatus>(suspending ? 'SUSPENDED' : currentStatus)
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
        title={t.admin.users.editTitle(user.email)}
        submitLabel={t.common.save}
        pendingLabel={t.common.saving}
        isPending={update.isPending}
        error={update.error}
        onSubmit={submit}
        onClose={onClose}
        returnFocusId={returnFocusId}
      >
        {permissions.principal && (
          <>
            <RoleField value={role} onChange={setRole} />
            <Field label={t.admin.status} hint={t.admin.users.statusHint}>
              <Select value={status} onChange={(_, data) => setStatus(parseStatus(data.value))}>
                <option value="ACTIVE">{t.admin.statuses.ACTIVE}</option>
                <option value="SUSPENDED">{t.admin.statuses.SUSPENDED}</option>
              </Select>
            </Field>
          </>
        )}
        {permissions.quota && (
          <Field label={t.admin.users.quota} hint={t.admin.users.quotaHint} validationMessage={invalidQuota ? t.admin.users.quotaInvalid : undefined}>
            <Input inputMode="decimal" value={quota} onChange={(_, data) => setQuota(data.value)} />
          </Field>
        )}
      </FormDialog>
      <ConfirmDialog
        open={confirming !== undefined}
        title={confirming?.status === 'SUSPENDED' ? t.admin.users.suspendTitle(user.email) : t.admin.users.makeUserTitle(user.email)}
        confirmLabel={confirming?.status === 'SUSPENDED' ? t.admin.suspend : t.admin.users.changeRole}
        onCancel={() => setConfirming(undefined)}
        onConfirm={() => {
          if (confirming) {
            save(confirming)
          }
          setConfirming(undefined)
        }}
      >
        {confirming?.status === 'SUSPENDED'
          ? t.admin.users.suspendBody
          : t.admin.users.makeUserBody}
      </ConfirmDialog>
    </>
  )
}
