import { Button, MessageBar, MessageBarActions, MessageBarBody } from '@fluentui/react-components'
import { ApiError } from '../api/client'

/** API messages are written for users; anything else gets a generic line. */
function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.'
}

export function ErrorState({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  return (
    <MessageBar intent="error">
      <MessageBarBody>{errorText(error)}</MessageBarBody>
      <MessageBarActions>
        <Button size="small" onClick={onRetry}>
          Retry
        </Button>
      </MessageBarActions>
    </MessageBar>
  )
}
