import {
  Body1,
  Button,
  Caption1,
  Menu,
  MenuItem,
  MenuList,
  MenuPopover,
  MenuTrigger,
  MessageBar,
  MessageBarBody,
  Spinner,
  Title3,
  Toolbar,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import {
  ArrowDownload20Regular,
  ArrowForward20Regular,
  ArrowReply20Regular,
  ArrowReplyAll20Regular,
  Attach16Regular,
  Delete20Regular,
  Dismiss20Regular,
  Edit20Regular,
  Flag20Regular,
  FlagOff20Regular,
  FolderArrowRight20Regular,
  MailRead20Regular,
  MailUnread20Regular,
} from '@fluentui/react-icons'
import { useEffect, useRef, useState } from 'react'
import { errorMessage } from '../api/client'
import { useFolders, useIdentities, useMe, useMessage, useRawLink } from '../api/queries'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useMessageActions } from './useMessageActions'
import { useCompose } from '../compose/ComposeContext'
import { forwardDraft, isSavedDraft, replyDraft, savedDraft } from '../compose/draft'
import type { MessageDetail } from '../api/types'
import { openDownload } from '../browser'
import { DeliveryStatus } from './DeliveryStatus'
import { ErrorState } from './ErrorState'
import { formatAddresses, formatFullDate, formatSize, isFlagged, isUnread } from './format'
import { MessageBody } from './MessageBody'

const useStyles = makeStyles({
  view: { display: 'flex', flexDirection: 'column', minHeight: 0, flexGrow: 1 },
  header: {
    display: 'flex',
    flexDirection: 'column',
    gap: tokens.spacingVerticalXS,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL}`,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  muted: { color: tokens.colorNeutralForeground3 },
  attachments: { display: 'flex', flexWrap: 'wrap', gap: tokens.spacingHorizontalS },
  center: { padding: tokens.spacingVerticalXXL },
})

interface MessageViewProps {
  readonly folder: string
  readonly uid: number
  readonly onClose: () => void
}

export function MessageView({ folder, uid, onClose }: MessageViewProps) {
  const styles = useStyles()
  const message = useMessage(folder, uid)
  const download = useDownload(folder, uid)
  const compose = useCompose()
  const me = useMe()
  const identities = useIdentities()
  const detail = message.data
  // Every address I may send as; just the mailbox until (or unless) the list loads.
  const mine = me.data ? [me.data.email, ...(identities.data?.map((i) => i.address) ?? [])] : []
  const canWrite = detail !== undefined && me.data !== undefined
  const actions = useMessageActions(folder)
  const folders = useFolders()
  const [confirmingDelete, setConfirmingDelete] = useState(false)
  const opened = useRef<number | undefined>(undefined)
  const unread = detail ? isUnread(detail.message.flags) : false
  const flagged = detail ? isFlagged(detail.message.flags) : false
  const inTrash = folder === 'trash'
  // A draft I saved opens again in the editor; there is nothing to reply to.
  const isDraft = detail !== undefined && isSavedDraft(detail.message)
  // A draft deleted from Drafts goes for good, with its Bcc; mail in the trash too.
  const deletesForGood = inTrash || (isDraft && folder === 'drafts')
  const failure = actions.setFlags.error ?? actions.move.error ?? actions.remove.error

  const busy = actions.setFlags.isPending || actions.markReadOnOpen.isPending || actions.move.isPending || actions.remove.isPending

  // Opening a message reads it, once per message; if that fails it stays unread, quietly.
  const { mutate: markRead } = actions.markReadOnOpen
  useEffect(() => {
    if (detail && isUnread(detail.message.flags) && opened.current !== uid) {
      opened.current = uid
      markRead({ uid, change: { seen: true } })
    }
  }, [detail, uid, markRead])

  /** Only the last action's failure is shown. */
  const fresh = () => {
    actions.setFlags.reset()
    actions.move.reset()
    actions.remove.reset()
  }
  const setFlagsTo = (change: { seen?: boolean; flagged?: boolean }) => {
    fresh()
    actions.setFlags.mutate({ uid, change })
  }
  const moveTo = (to: string) => {
    fresh()
    actions.move.mutate({ uid, to }, { onSuccess: onClose })
  }
  const remove = () => {
    fresh()
    actions.remove.mutate(uid, { onSuccess: onClose })
  }

  return (
    <section className={styles.view} aria-label="Reading pane">
      <Toolbar aria-label="Message actions">
        {isDraft ? (
          <Button
            appearance="subtle"
            icon={<Edit20Regular />}
            disabled={!canWrite}
            onClick={() => {
              compose(savedDraft(detail))
              // Each save replaces the draft, so this copy is soon gone.
              onClose()
            }}
          >
            Edit draft
          </Button>
        ) : (
          <>
            <Button
              appearance="subtle"
              icon={<ArrowReply20Regular />}
              disabled={!canWrite}
              onClick={() => detail && me.data && compose(replyDraft(detail, mine, false))}
            >
              Reply
            </Button>
            <Button
              appearance="subtle"
              icon={<ArrowReplyAll20Regular />}
              disabled={!canWrite}
              onClick={() => detail && me.data && compose(replyDraft(detail, mine, true))}
            >
              Reply all
            </Button>
            <Button
              appearance="subtle"
              icon={<ArrowForward20Regular />}
              disabled={!detail}
              onClick={() => detail && compose(forwardDraft(detail))}
            >
              Forward
            </Button>
          </>
        )}
        <Button
          appearance="subtle"
          icon={unread ? <MailRead20Regular /> : <MailUnread20Regular />}
          disabled={!detail}
          disabledFocusable={busy}
          onClick={() => setFlagsTo({ seen: unread })}
        >
          {unread ? 'Mark read' : 'Mark unread'}
        </Button>
        <Button
          appearance="subtle"
          icon={flagged ? <FlagOff20Regular /> : <Flag20Regular />}
          aria-pressed={flagged}
          disabled={!detail}
          disabledFocusable={busy}
          onClick={() => setFlagsTo({ flagged: !flagged })}
        >
          Flag
        </Button>
        <Menu>
          <MenuTrigger disableButtonEnhancement>
            <Button appearance="subtle" icon={<FolderArrowRight20Regular />} disabled={!detail || !folders.data} disabledFocusable={busy}>
              Move to
            </Button>
          </MenuTrigger>
          <MenuPopover>
            <MenuList>
              {folders.data
                ?.filter((f) => f.id !== folder)
                .map((f) => (
                  <MenuItem key={f.id} onClick={() => moveTo(f.id)}>
                    {f.name}
                  </MenuItem>
                ))}
            </MenuList>
          </MenuPopover>
        </Menu>
        <Button
          appearance="subtle"
          icon={<Delete20Regular />}
          disabled={!detail}
          disabledFocusable={busy}
          onClick={() => (deletesForGood ? setConfirmingDelete(true) : remove())}
        >
          {deletesForGood ? 'Delete forever' : 'Delete'}
        </Button>
        <Button appearance="subtle" icon={<ArrowDownload20Regular />} disabled={download.busy} onClick={download.start}>
          Download original
        </Button>
        <Button appearance="subtle" icon={<Dismiss20Regular />} aria-label="Close message" onClick={onClose} />
      </Toolbar>
      {failure && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(failure)}</MessageBarBody>
        </MessageBar>
      )}
      <ConfirmDialog
        open={confirmingDelete}
        title="Delete this message for good?"
        confirmLabel="Delete forever"
        onCancel={() => setConfirmingDelete(false)}
        onConfirm={() => {
          setConfirmingDelete(false)
          remove()
        }}
      >
        It cannot be brought back.
      </ConfirmDialog>
      {download.error && (
        <MessageBar intent="error">
          <MessageBarBody>{download.error}</MessageBarBody>
        </MessageBar>
      )}
      {message.isPending && <Spinner className={styles.center} label="Loading message" />}
      {message.isError && <ErrorState error={message.error} onRetry={() => void message.refetch()} />}
      {message.data && <MessageContent detail={message.data} />}
    </section>
  )
}

function MessageContent({ detail }: { detail: MessageDetail }) {
  const styles = useStyles()
  const { message, body } = detail
  const attachments = body?.attachments?.filter((a) => !a.inline) ?? []
  return (
    <>
      <header className={styles.header}>
        <Title3 as="h2">{message.subject || '(no subject)'}</Title3>
        <Body1>From: {formatAddresses(message.from)}</Body1>
        <Caption1 className={styles.muted}>To: {formatAddresses(message.to)}</Caption1>
        {body?.cc && body.cc.length > 0 && <Caption1 className={styles.muted}>Cc: {formatAddresses(body.cc)}</Caption1>}
        <Caption1 className={styles.muted}>{formatFullDate(message.internalDate)}</Caption1>
        {attachments.length > 0 && (
          <div className={styles.attachments} aria-label="Attachments">
            {attachments.map((a) => (
              <Caption1 key={a.part}>
                <Attach16Regular aria-hidden /> {a.filename || a.contentType} ({formatSize(a.size)})
              </Caption1>
            ))}
          </div>
        )}
      </header>
      <DeliveryStatus delivery={message.delivery} />
      {detail.bodyTooLarge && <Notice text="This message is too large to show here. Download the original to read it." />}
      {detail.bodyMissing && <Notice text="The content of this message is not available yet. Try again in a moment." />}
      {body && <MessageBody body={body} />}
    </>
  )
}

function Notice({ text }: { text: string }) {
  return (
    <MessageBar intent="warning">
      <MessageBarBody>{text}</MessageBarBody>
    </MessageBar>
  )
}

function useDownload(folder: string, uid: number) {
  const rawLink = useRawLink()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  async function start(): Promise<void> {
    setBusy(true)
    setError(undefined)
    try {
      openDownload(await rawLink(folder, uid))
    } catch {
      setError('Could not download the original message. Try again.')
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, start: () => void start() }
}
