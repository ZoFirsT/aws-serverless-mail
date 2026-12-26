import { RECOVERY_KEY, RECOVERY_PATH, useRecovery } from '../api/queries'
import { useI18n } from '../i18n/useI18n'
import { ConfirmedAddressCard } from './ConfirmedAddressCard'

/** The outside address that gets a code when the password is forgotten (#114). */
export function RecoveryCard() {
  const { t } = useI18n()
  const recovery = useRecovery()
  return (
    <ConfirmedAddressCard title={t.recovery.title} words={t.recovery} path={RECOVERY_PATH} queryKey={RECOVERY_KEY} setting={recovery} />
  )
}
