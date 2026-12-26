import { FORWARDING_KEY, FORWARDING_PATH, useForwarding } from '../api/queries'
import { useI18n } from '../i18n/useI18n'
import { ConfirmedAddressCard } from './ConfirmedAddressCard'

/** Forwards new Inbox mail to one verified outside address (#23). */
export function ForwardingSection() {
  const { t } = useI18n()
  const forwarding = useForwarding()
  const { stopped, address = '' } = forwarding.data ?? {}
  return (
    <ConfirmedAddressCard
      words={t.forwarding}
      path={FORWARDING_PATH}
      queryKey={FORWARDING_KEY}
      setting={forwarding}
      notice={stopped && t.forwarding.stopped[stopped](address)}
    />
  )
}
