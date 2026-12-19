import {
  Button,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
} from '@fluentui/react-components'
import { type ReactNode, useLayoutEffect } from 'react'
import { useI18n } from '../i18n/useI18n'

interface ConfirmDialogProps {
  readonly open: boolean
  readonly title: string
  readonly confirmLabel: string
  readonly onConfirm: () => void
  readonly onCancel: () => void
  readonly children: ReactNode
}

/**
 * Rendered inside the dialog: gives focus back to the element that had it when
 * the dialog opened, once the dialog is gone. Fluent does that only for a
 * dialog opened by its DialogTrigger; these open from state, so focus was left
 * on the page body. Keyboard users lost their place, and a drawer behind the
 * dialog stopped being the active modal, which hid it from screen readers (#114).
 */
function ReturnFocus(): null {
  // A layout effect runs before Fluent's own effect moves focus into the dialog,
  // and its cleanup after the dialog's focus trap has let go.
  useLayoutEffect(() => {
    const active = document.activeElement
    const returnTo = active instanceof HTMLElement && active !== document.body ? active : null
    return () => {
      // Gone with what the dialog confirmed (a closed drawer, a deleted row): nothing to return to.
      if (returnTo?.isConnected) {
        returnTo.focus()
      }
    }
  }, [])
  return null
}

/** Asks before a change that is hard to undo; an alert dialog, so it is announced as one. */
export function ConfirmDialog({ open, title, confirmLabel, onConfirm, onCancel, children }: ConfirmDialogProps) {
  const { t } = useI18n()
  return (
    <Dialog modalType="alert" open={open} onOpenChange={(_, data) => !data.open && onCancel()}>
      <DialogSurface>
        <ReturnFocus />
        <DialogBody>
          <DialogTitle>{title}</DialogTitle>
          <DialogContent>{children}</DialogContent>
          <DialogActions>
            <Button appearance="secondary" onClick={onCancel}>
              {t.common.cancel}
            </Button>
            <Button appearance="primary" onClick={onConfirm}>
              {confirmLabel}
            </Button>
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  )
}
