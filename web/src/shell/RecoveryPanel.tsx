import { RECOVERY_KEY, RECOVERY_PATH, useRecovery } from '../api/queries'
import { useI18n } from '../i18n/useI18n'
import { ConfirmedAddressPanel } from './ConfirmedAddressPanel'

interface RecoveryPanelProps {
  readonly open: boolean
  readonly onClose: () => void
}

/** A side panel for the outside address that gets a code when the password is forgotten (#114). */
export function RecoveryPanel({ open, onClose }: RecoveryPanelProps) {
  const { t } = useI18n()
  const recovery = useRecovery()
  return (
    <ConfirmedAddressPanel open={open} onClose={onClose} words={t.recovery} path={RECOVERY_PATH} queryKey={RECOVERY_KEY} setting={recovery} />
  )
}
