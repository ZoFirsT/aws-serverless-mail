import { MessageBar, MessageBarBody } from '@fluentui/react-components'
import { useI18n } from '../i18n/useI18n'

/** The store refuses every mailbox and alias change on a suspended domain, for every role. */
export function SuspendedNotice() {
  const { t } = useI18n()
  return (
    <MessageBar intent="warning">
      <MessageBarBody>{t.admin.suspendedNotice}</MessageBarBody>
    </MessageBar>
  )
}
