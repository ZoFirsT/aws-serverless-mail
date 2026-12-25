import {
  Body1,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
  Field,
  Input,
  MessageBar,
  MessageBarBody,
  makeStyles,
  tokens,
  useId,
} from '@fluentui/react-components'
import { type ReactNode, useEffect, useRef, useState } from 'react'
import { errorMessage } from '../api/client'
import { DANGER_TONE } from '../design/componentStyles'
import { useI18n } from '../i18n/useI18n'
import { ReturnFocus } from '../ui/ReturnFocus'
import { useAliases } from './directoryQueries'
import { formatBytes } from './format'
import { mailboxUses } from './rules'
import type { DirectoryUser, DomainSummary } from './types'

const useStyles = makeStyles({
  // minmax(0): a field's own width would make the column wider than a phone.
  content: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM },
  list: {
    display: 'grid',
    gap: tokens.spacingVerticalXS,
    margin: 0,
    paddingLeft: tokens.spacingHorizontalXL,
    overflowWrap: 'anywhere',
  },
  instead: { display: 'grid', gap: tokens.spacingVerticalS, justifyItems: 'start' },
  // The address is long and must be read to the end: it wraps instead of being cut.
  title: { overflowWrap: 'anywhere' },
})

interface DeleteMailboxDialogProps {
  readonly domain: DomainSummary
  readonly user: DirectoryUser
  readonly isPending: boolean
  readonly error: unknown
  /** Where focus goes afterwards, for ReturnFocus: the menu that opened this is closed, and its row may be gone. */
  readonly returnFocusId: string
  readonly onDelete: () => void
  readonly onCancel: () => void
  /** Absent when the mailbox cannot be suspended: nobody signs in to it, or it is already. */
  readonly onSuspendInstead?: () => void
}

/**
 * The last stop before a mailbox is gone for good. Nothing here deletes by
 * accident: focus starts on Cancel, a click beside the dialog does nothing, Enter
 * in the field does nothing, and the red button works only once the loss is
 * accepted and the whole address is typed.
 */
export function DeleteMailboxDialog(props: DeleteMailboxDialogProps) {
  const { domain, user, isPending, onCancel, onDelete } = props
  const { t } = useI18n()
  const styles = useStyles()
  const words = t.admin.users.remove
  const aliases = useAliases(domain.name)
  const uses = mailboxUses(user.email, domain, aliases.data ?? [], words)
  const [accepted, setAccepted] = useState(false)
  const [typed, setTyped] = useState('')
  const confirmed = accepted && typed.trim().toLowerCase() === user.email
  const warningId = useId('delete-mailbox-warning')
  const cancelRef = useRef<HTMLButtonElement>(null)
  // After Fluent's own effect, which would focus the first control of the content.
  useEffect(() => cancelRef.current?.focus(), [])

  return (
    <Dialog modalType="alert" open onOpenChange={(_, data) => !data.open && !isPending && onCancel()}>
      <DialogSurface aria-describedby={warningId}>
        <ReturnFocus fallbackId={props.returnFocusId} />
        <DialogBody>
          <DialogTitle className={styles.title}>{words.title(user.email)}</DialogTitle>
          <DialogContent className={styles.content}>
            {uses.length > 0 ? (
              <StillInUse uses={uses} warningId={warningId} />
            ) : (
              <>
                <WhatIsLost domain={domain} user={user} warningId={warningId} />
                {props.onSuspendInstead && (
                  <div className={styles.instead}>
                    <Body1>{words.suspendHint}</Body1>
                    <Button size="small" onClick={props.onSuspendInstead} disabled={isPending}>
                      {words.suspendInstead}
                    </Button>
                  </div>
                )}
                <Checkbox
                  label={words.understand}
                  checked={accepted}
                  onChange={(_, data) => setAccepted(data.checked === true)}
                  disabled={isPending}
                />
                <Field label={words.confirm(user.email)}>
                  <Input
                    value={typed}
                    onChange={(_, data) => setTyped(data.value)}
                    disabled={isPending}
                    type="text"
                    inputMode="email"
                    autoCapitalize="none"
                    autoComplete="off"
                    spellCheck={false}
                  />
                </Field>
              </>
            )}
            {props.error !== undefined && props.error !== null && (
              <MessageBar intent="error">
                <MessageBarBody role="alert">{errorMessage(props.error, t.errors)}</MessageBarBody>
              </MessageBar>
            )}
          </DialogContent>
          <DialogActions>
            <Button ref={cancelRef} appearance="secondary" onClick={onCancel} disabled={isPending}>
              {t.common.cancel}
            </Button>
            {uses.length === 0 && (
              // Pending keeps it focusable: focus stays in the dialog, on what the reader waits for.
              <Button appearance="primary" data-tone={DANGER_TONE} onClick={onDelete} disabled={!confirmed} disabledFocusable={isPending}>
                {isPending ? words.deleting : words.open}
              </Button>
            )}
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  )
}

interface WhatIsLostProps {
  readonly domain: DomainSummary
  readonly user: DirectoryUser
  readonly warningId: string
}

function WhatIsLost({ domain, user, warningId }: WhatIsLostProps) {
  const { t } = useI18n()
  const words = t.admin.users.remove
  return (
    <>
      <MessageBar intent="error">
        <MessageBarBody id={warningId}>{words.warning}</MessageBarBody>
      </MessageBar>
      <Items>
        <li>{words.mail(formatBytes(user.usedBytes))}</li>
        {user.signIn && <li>{words.signIn}</li>}
        <li>{domain.catchAll ? words.toCatchAll(domain.catchAll) : words.bounces}</li>
      </Items>
    </>
  )
}

function StillInUse({ uses, warningId }: { readonly uses: readonly string[]; readonly warningId: string }) {
  const { t } = useI18n()
  const words = t.admin.users.remove
  return (
    <>
      <MessageBar intent="warning">
        <MessageBarBody id={warningId}>{words.inUse}</MessageBarBody>
      </MessageBar>
      <Items>
        {uses.map((use) => (
          <li key={use}>{use}</li>
        ))}
      </Items>
      <Body1>{words.inUseHint}</Body1>
    </>
  )
}

function Items({ children }: { readonly children: ReactNode }) {
  return <ul className={useStyles().list}>{children}</ul>
}
