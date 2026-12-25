import { Button, MessageBar, MessageBarActions, MessageBarBody } from '@fluentui/react-components'
import { useI18n } from '../i18n/useI18n'
import { useUiStyles } from '../ui/styles'
import type { MailboxDeletion } from './useMailboxDeletion'

/**
 * Says that a mailbox was deleted. The region is always there, or screen readers
 * would not read what appears in it; while it is empty it takes no space.
 */
export function DeletionNotice({ deletion }: { readonly deletion: MailboxDeletion }) {
  const { t } = useI18n()
  const ui = useUiStyles()
  const { deleted } = deletion
  return (
    <div role="status" className={deleted ? undefined : ui.visuallyHidden}>
      {deleted && (
        <MessageBar intent="success">
          <MessageBarBody>{t.admin.users.remove.done(deleted)}</MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={deletion.dismiss}>
              {t.admin.dismiss}
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
    </div>
  )
}
