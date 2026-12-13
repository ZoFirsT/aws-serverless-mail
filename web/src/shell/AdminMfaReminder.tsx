import { Button, MessageBar, MessageBarActions, MessageBarBody } from '@fluentui/react-components'
import type { AuthService } from '../auth/types'
import { useTotpEnabled } from './useTotpEnabled'

/** Roles that can change other people's mail; they should not rely on a password alone (#49). */
const ADMIN_ROLES: ReadonlySet<string> = new Set(['SUPER_ADMIN', 'DOMAIN_ADMIN'])

interface AdminMfaReminderProps {
  readonly auth: AuthService
  readonly role: string
  readonly onSetUp: () => void
}

export function AdminMfaReminder({ auth, role, onSetUp }: AdminMfaReminderProps) {
  const isAdmin = ADMIN_ROLES.has(role)
  const mfa = useTotpEnabled(auth, isAdmin)
  // Remind on "off" and also when the state cannot be read: an admin should not rely on a guess.
  if (!isAdmin || mfa.isPending || mfa.data === true) {
    return null
  }
  return (
    <MessageBar intent="warning" layout="singleline">
      <MessageBarBody>Admin accounts should use two-step verification. It will soon be required.</MessageBarBody>
      <MessageBarActions>
        <Button size="small" onClick={onSetUp}>
          Set up two-step verification
        </Button>
      </MessageBarActions>
    </MessageBar>
  )
}
