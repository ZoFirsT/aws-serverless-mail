import { Button, MessageBar, MessageBarActions, MessageBarBody } from '@fluentui/react-components'
import { errorMessage } from '../api/client'
import { useI18n } from '../i18n/useI18n'

export function ErrorState({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const { t } = useI18n()
  return (
    <MessageBar intent="error">
      <MessageBarBody>{errorMessage(error, t.errors)}</MessageBarBody>
      <MessageBarActions>
        <Button size="small" onClick={onRetry}>
          {t.common.retry}
        </Button>
      </MessageBarActions>
    </MessageBar>
  )
}
