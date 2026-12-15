import { MessageBar, MessageBarBody } from '@fluentui/react-components'

/** The store refuses every mailbox and alias change on a suspended domain, for every role. */
export function SuspendedNotice() {
  return (
    <MessageBar intent="warning">
      <MessageBarBody>The domain is suspended. Lift the suspension to change mailboxes and aliases.</MessageBarBody>
    </MessageBar>
  )
}
