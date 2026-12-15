import { Button, MessageBar, MessageBarActions, MessageBarBody } from '@fluentui/react-components'
import { errorMessage } from '../api/client'

export function ErrorState({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  return (
    <MessageBar intent="error">
      <MessageBarBody>{errorMessage(error)}</MessageBarBody>
      <MessageBarActions>
        <Button size="small" onClick={onRetry}>
          Retry
        </Button>
      </MessageBarActions>
    </MessageBar>
  )
}
