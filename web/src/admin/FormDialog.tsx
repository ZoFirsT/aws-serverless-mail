import {
  Button,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
  MessageBar,
  MessageBarBody,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import type { FormEvent, ReactNode } from 'react'
import { errorMessage } from '../api/client'
import { useI18n } from '../i18n/useI18n'
import { ReturnFocus } from '../ui/ReturnFocus'
import { DANGER_TONE } from '../design/componentStyles'

const useStyles = makeStyles({
  // A column that may shrink: a long message wraps instead of widening the dialog's content.
  content: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM },
})

interface FormDialogProps {
  readonly title: string
  readonly submitLabel: string
  readonly pendingLabel: string
  readonly isPending: boolean
  /** The API's refusal, shown under the fields; the dialog stays open. */
  readonly error?: unknown
  readonly onSubmit: () => void
  readonly onClose: () => void
  /** Submitting destroys something for good: the button says so in red. */
  readonly destructive?: boolean
  /** Where focus goes afterwards when what opened this is gone, as a menu's item is. */
  readonly returnFocusId?: string
  readonly children: ReactNode
}

/** A dialog around one form: the browser's own validation is off, the fields validate themselves. */
export function FormDialog({ title, submitLabel, pendingLabel, isPending, error, onSubmit, onClose, destructive = false, returnFocusId, children }: FormDialogProps) {
  const { t } = useI18n()
  const styles = useStyles()

  function handleSubmit(event: FormEvent): void {
    event.preventDefault()
    onSubmit()
  }

  return (
    <Dialog open onOpenChange={(_, data) => !data.open && !isPending && onClose()}>
      <DialogSurface>
        <ReturnFocus fallbackId={returnFocusId} />
        <form onSubmit={handleSubmit} noValidate>
          <DialogBody>
            <DialogTitle>{title}</DialogTitle>
            <DialogContent className={styles.content}>
              {children}
              {error !== undefined && error !== null && (
                <MessageBar intent="error">
                  <MessageBarBody>{errorMessage(error, t.errors)}</MessageBarBody>
                </MessageBar>
              )}
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={onClose} disabled={isPending}>
                {t.common.cancel}
              </Button>
              <Button appearance="primary" type="submit" data-tone={destructive ? DANGER_TONE : undefined} disabled={isPending}>
                {isPending ? pendingLabel : submitLabel}
              </Button>
            </DialogActions>
          </DialogBody>
        </form>
      </DialogSurface>
    </Dialog>
  )
}
