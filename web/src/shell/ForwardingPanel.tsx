import { FORWARDING_KEY, FORWARDING_PATH, useForwarding } from '../api/queries'
import { useI18n } from '../i18n/useI18n'
import { ConfirmedAddressPanel } from './ConfirmedAddressPanel'

interface ForwardingPanelProps {
  readonly open: boolean
  readonly onClose: () => void
}

/** A side panel to forward new Inbox mail to one verified outside address (#23). */
export function ForwardingPanel({ open, onClose }: ForwardingPanelProps) {
  const { t } = useI18n()
  const forwarding = useForwarding()
  const { stopped, address = '' } = forwarding.data ?? {}
  return (
    <ConfirmedAddressPanel
      open={open}
      onClose={onClose}
      words={t.forwarding}
      path={FORWARDING_PATH}
      queryKey={FORWARDING_KEY}
      setting={forwarding}
      notice={stopped && t.forwarding.stopped[stopped](address)}
    />
  )
}
