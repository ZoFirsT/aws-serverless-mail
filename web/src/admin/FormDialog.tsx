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
import { adminErrorMessage } from './labels'
import { useI18n } from '../i18n/useI18n'
import { ReturnFocus } from '../ui/ReturnFocus'

const useStyles = makeStyles({
  content: { display: 'grid', gap: tokens.spacingVerticalM },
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
  readonly children: ReactNode
}

/** A dialog around one form: the browser's own validation is off, the fields validate themselves. */
export function FormDialog({ title, submitLabel, pendingLabel, isPending, error, onSubmit, onClose, children }: FormDialogProps) {
  const { t } = useI18n()
  const styles = useStyles()

  function handleSubmit(event: FormEvent): void {
    event.preventDefault()
    onSubmit()
  }

  return (
    <Dialog open onOpenChange={(_, data) => !data.open && !isPending && onClose()}>
      <DialogSurface>
        <ReturnFocus />
        <form onSubmit={handleSubmit} noValidate>
          <DialogBody>
            <DialogTitle>{title}</DialogTitle>
            <DialogContent className={styles.content}>
              {children}
              {error !== undefined && error !== null && (
                <MessageBar intent="error">
                  <MessageBarBody>{adminErrorMessage(error, t.admin)}</MessageBarBody>
                </MessageBar>
              )}
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={onClose} disabled={isPending}>
                {t.common.cancel}
              </Button>
              <Button appearance="primary" type="submit" disabled={isPending}>
                {isPending ? pendingLabel : submitLabel}
              </Button>
            </DialogActions>
          </DialogBody>
        </form>
      </DialogSurface>
    </Dialog>
  )
}
