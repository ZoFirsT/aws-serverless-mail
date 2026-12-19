import {
  Body1,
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
import { Checkmark20Regular, Copy20Regular } from '@fluentui/react-icons'
import { useI18n } from '../i18n/useI18n'
import { ReturnFocus } from '../ui/ReturnFocus'
import { useCopy } from '../ui/useCopy'

const useStyles = makeStyles({
  content: { display: 'grid', gap: tokens.spacingVerticalM },
  details: {
    display: 'grid',
    gridTemplateColumns: 'max-content 1fr',
    columnGap: tokens.spacingHorizontalL,
    rowGap: tokens.spacingVerticalS,
    margin: 0,
  },
  label: { color: tokens.colorNeutralForeground3 },
  value: { margin: 0, fontFamily: tokens.fontFamilyMonospace, wordBreak: 'break-all', userSelect: 'all' },
})

export interface Credential {
  readonly email: string
  readonly password: string
}

interface CredentialDialogProps {
  readonly credential: Credential
  /** Where focus goes afterwards: the form that led here is gone by then. */
  readonly returnFocusId: string
  readonly onClose: () => void
}

/**
 * A new temporary password, shown this once. An alert dialog, so a click beside
 * it does not throw the password away.
 */
export function CredentialDialog({ credential, returnFocusId, onClose }: CredentialDialogProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const { copied, copyFailed, copy } = useCopy()
  const words = t.admin.users.credential
  const site = window.location.origin
  const message = words.message(site, credential.email, credential.password)

  return (
    <Dialog modalType="alert" open onOpenChange={(_, data) => !data.open && onClose()}>
      <DialogSurface>
        <ReturnFocus fallbackId={returnFocusId} />
        <DialogBody>
          <DialogTitle>{words.title(credential.email)}</DialogTitle>
          <DialogContent className={styles.content}>
            <Body1>{words.explain}</Body1>
            <dl className={styles.details}>
              <dt className={styles.label}>{words.site}</dt>
              <dd className={styles.value}>{site}</dd>
              <dt className={styles.label}>{t.signIn.email}</dt>
              <dd className={styles.value}>{credential.email}</dd>
              <dt className={styles.label}>{words.password}</dt>
              <dd className={styles.value}>{credential.password}</dd>
            </dl>
            <div role="status">{copied === undefined ? '' : t.admin.dns.copiedToClipboard}</div>
            {copyFailed && (
              <MessageBar intent="warning">
                <MessageBarBody>{t.admin.dns.copyFailed}</MessageBarBody>
              </MessageBar>
            )}
          </DialogContent>
          <DialogActions>
            <Button appearance="secondary" onClick={onClose}>
              {words.done}
            </Button>
            <Button
              appearance="primary"
              icon={copied === undefined ? <Copy20Regular /> : <Checkmark20Regular />}
              onClick={() => void copy('message', message)}
            >
              {words.copyMessage}
            </Button>
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  )
}
