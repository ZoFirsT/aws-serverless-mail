import {
  Button,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
} from '@fluentui/react-components'
import type { ReactNode } from 'react'
import { ReturnFocus } from './ReturnFocus'
import { DANGER_TONE } from '../design/componentStyles'
import { useI18n } from '../i18n/useI18n'

interface ConfirmDialogProps {
  readonly open: boolean
  readonly title: string
  readonly confirmLabel: string
  readonly onConfirm: () => void
  readonly onCancel: () => void
  /** Confirming destroys something for good: the button says so in red. */
  readonly destructive?: boolean
  readonly children: ReactNode
}

/** Asks before a change that is hard to undo; an alert dialog, so it is announced as one. */
export function ConfirmDialog({ open, title, confirmLabel, onConfirm, onCancel, destructive = false, children }: ConfirmDialogProps) {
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
            <Button appearance="primary" data-tone={destructive ? DANGER_TONE : undefined} onClick={onConfirm}>
              {confirmLabel}
            </Button>
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  )
}
