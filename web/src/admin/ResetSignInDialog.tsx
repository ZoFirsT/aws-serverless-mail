import { MessageBar, MessageBarBody, Radio, RadioGroup } from '@fluentui/react-components'
import { useState } from 'react'
import type { Credential } from './CredentialDialog'
import { useResetPassword, useResetTotp } from './directoryQueries'
import { FormDialog } from './FormDialog'
import { localOf } from './rules'
import type { DirectoryUser } from './types'
import { useI18n } from '../i18n/useI18n'

type What = 'password' | 'totp'

interface ResetSignInDialogProps {
  readonly domain: string
  readonly user: DirectoryUser
  readonly returnFocusId: string
  readonly onClose: () => void
  readonly onPassword: (credential: Credential) => void
  readonly onTotpReset: (email: string) => void
}

/** For a user who forgot the password or lost the phone: two resets, one at a time. */
export function ResetSignInDialog({ domain, user, returnFocusId, onClose, onPassword, onTotpReset }: ResetSignInDialogProps) {
  const { t } = useI18n()
  const words = t.admin.users.reset
  const password = useResetPassword(domain)
  const totp = useResetTotp(domain)
  const [what, setWhat] = useState<What>('password')

  function submit(): void {
    const local = localOf(user.email)
    if (what === 'password') {
      password.mutate(local, {
        onSuccess: (reset) => {
          onClose()
          onPassword({ email: reset.email, password: reset.temporaryPassword })
        },
      })
      return
    }
    totp.mutate(local, {
      onSuccess: () => {
        onClose()
        onTotpReset(user.email)
      },
    })
  }

  return (
    <FormDialog
      title={words.title(user.email)}
      submitLabel={words.submit}
      pendingLabel={words.pending}
      isPending={password.isPending || totp.isPending}
      error={what === 'password' ? password.error : totp.error}
      onSubmit={submit}
      onClose={onClose}
      returnFocusId={returnFocusId}
    >
      <RadioGroup aria-label={words.what} value={what} onChange={(_, data) => setWhat(data.value === 'totp' ? 'totp' : 'password')}>
        <Radio value="password" label={words.password} />
        <Radio value="totp" label={words.totp} />
      </RadioGroup>
      <MessageBar intent="warning" layout="multiline">
        <MessageBarBody>{words.check}</MessageBarBody>
      </MessageBar>
    </FormDialog>
  )
}
