import {
  Avatar,
  Body1Strong,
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
  Toolbar,
  Tooltip,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import {
  ArrowDownload20Regular,
  ArrowForward20Regular,
  ArrowReply20Regular,
  ArrowReplyAll20Regular,
  Delete20Regular,
  Dismiss20Regular,
  Edit20Regular,
  Flag20Regular,
  FlagOff20Regular,
  FolderArrowRight20Regular,
  MailRead20Regular,
  MailUnread20Regular,
} from '@fluentui/react-icons'
import { useEffect, useMemo, useRef, useState } from 'react'
import { errorMessage } from '../api/client'
import { useFolders, useInlineImages, useMe, useMessage, useMyAddresses, useRawLink } from '../api/queries'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useMessageActions } from './useMessageActions'
import { useCompose } from '../compose/ComposeContext'
import { forwardDraft, isSavedDraft, replyDraft, savedDraft } from '../compose/draft'
import type { MessageDetail } from '../api/types'
import { openDownload } from '../browser'
import { DeliveryStatus } from './DeliveryStatus'
import { ErrorState } from './ErrorState'
import { AttachmentDownloads } from './AttachmentDownloads'
import { formatAddresses, formatFullDate, isFlagged, isUnread } from './format'
import { splitAttachments } from './inlineImages'
import { MessageBody } from './MessageBody'
import { moveTargets } from './moveTargets'
import { ToolbarAction } from './ToolbarAction'
import { folderLabel, useI18n } from '../i18n/useI18n'
import { useUiStyles } from '../ui/styles'
import { NARROW_MEDIA } from '../shell/useNarrow'

const useStyles = makeStyles({
  view: { display: 'flex', flexDirection: 'column', minHeight: 0, flexGrow: 1, overflowY: 'auto' },
  // ToolbarAction drops its words by the width of this box.
  tools: {
    containerType: 'inline-size',
    flexShrink: 0,
    position: 'sticky',
    top: 0,
    zIndex: 1,
    backgroundColor: tokens.colorNeutralBackground1,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  toolbar: { flexWrap: 'wrap', padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalM}` },
  // Closing stands apart at the end of the row, as on a window.
  close: { marginLeft: 'auto' },
  header: {
    display: 'flex',
    flexDirection: 'column',
    flexShrink: 0,
    gap: tokens.spacingVerticalL,
    // The sides give way with the screen, before the words have to.
    padding: `${tokens.spacingVerticalXXL} clamp(${tokens.spacingHorizontalL}, 2.5vw, ${tokens.spacingHorizontalXXXL}) ${tokens.spacingVerticalL}`,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
    // A long address or subject has no space to break at.
    overflowWrap: 'anywhere',
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalL} ${tokens.spacingHorizontalL}` },
  },
  // Large and light. The words are the sender's, maybe Thai, so they are never drawn closer together.
  subject: {
    margin: 0,
    fontSize: '28px',
    lineHeight: '38px',
    fontWeight: 300,
    [NARROW_MEDIA]: { fontSize: '22px', lineHeight: '32px' },
  },
  sender: { display: 'flex', alignItems: 'flex-start', gap: tokens.spacingHorizontalM },
  avatar: { flexShrink: 0 },
  people: { display: 'flex', flexDirection: 'column', gap: '2px', flexGrow: 1, minWidth: 0 },
  // The date keeps to the right, and goes under the names when there is no room beside them.
  top: { display: 'flex', flexWrap: 'wrap', alignItems: 'baseline', columnGap: tokens.spacingHorizontalM },
  from: { flexGrow: 1 },
  address: { fontWeight: tokens.fontWeightRegular, color: tokens.colorNeutralForeground3 },
  center: { padding: tokens.spacingVerticalXXL },
})

interface MessageViewProps {
  readonly folder: string
  readonly uid: number
  readonly onClose: () => void
}

export function MessageView({ folder, uid, onClose }: MessageViewProps) {
  const styles = useStyles()
  const { t, locale } = useI18n()
  const message = useMessage(folder, uid)
  const download = useDownload(folder, uid)
  const compose = useCompose()
  const me = useMe()
  const detail = message.data
  const mine = useMyAddresses()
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
    <section className={styles.view} aria-label={t.message.readingPane}>
      <div className={styles.tools}>
        <Toolbar aria-label={t.message.actions} className={styles.toolbar}>
          {isDraft ? (
            <ToolbarAction
              primary
              label={t.message.editDraft}
              icon={<Edit20Regular />}
              disabled={!canWrite}
              onClick={() => {
                compose(savedDraft(detail))
                // Each save replaces the draft, so this copy is soon gone.
                onClose()
              }}
            />
          ) : (
            <>
              <ToolbarAction
                primary
                label={t.message.reply}
                icon={<ArrowReply20Regular />}
                disabled={!canWrite}
                onClick={() => detail && me.data && compose(replyDraft(detail, mine, false, t.compose, locale))}
              />
              <ToolbarAction
                primary
                label={t.message.replyAll}
                icon={<ArrowReplyAll20Regular />}
                disabled={!canWrite}
                onClick={() => detail && me.data && compose(replyDraft(detail, mine, true, t.compose, locale))}
              />
              <ToolbarAction
                primary
                label={t.message.forward}
                icon={<ArrowForward20Regular />}
                disabled={!detail}
                onClick={() => detail && compose(forwardDraft(detail, t.compose, locale))}
              />
            </>
          )}
          <ToolbarAction
            label={unread ? t.message.markRead : t.message.markUnread}
            icon={unread ? <MailRead20Regular /> : <MailUnread20Regular />}
            disabled={!detail}
            disabledFocusable={busy}
            onClick={() => setFlagsTo({ seen: unread })}
          />
          <ToolbarAction
            label={t.message.flag}
            icon={flagged ? <FlagOff20Regular /> : <Flag20Regular />}
            aria-pressed={flagged}
            disabled={!detail}
            disabledFocusable={busy}
            onClick={() => setFlagsTo({ flagged: !flagged })}
          />
          <Menu>
            <MenuTrigger disableButtonEnhancement>
              <ToolbarAction
                label={t.message.moveTo}
                icon={<FolderArrowRight20Regular />}
                disabled={!detail || !folders.data}
                disabledFocusable={busy}
              />
            </MenuTrigger>
            <MenuPopover>
              <MenuList>
                {detail &&
                  moveTargets(folders.data ?? [], folder, [detail.message], mine).map((f) => (
                    <MenuItem key={f.id} onClick={() => moveTo(f.id)}>
                      {folderLabel(t, f)}
                    </MenuItem>
                  ))}
              </MenuList>
            </MenuPopover>
          </Menu>
          <ToolbarAction
            label={deletesForGood ? t.message.deleteForever : t.message.delete}
            icon={<Delete20Regular />}
            disabled={!detail}
            disabledFocusable={busy}
            onClick={() => (deletesForGood ? setConfirmingDelete(true) : remove())}
          />
          <ToolbarAction label={t.message.downloadOriginal} icon={<ArrowDownload20Regular />} disabled={download.busy} onClick={download.start} />
          <Tooltip content={t.message.closeMessage} relationship="label">
            <Button className={styles.close} appearance="subtle" icon={<Dismiss20Regular />} onClick={onClose} />
          </Tooltip>
        </Toolbar>
        {/* Failures sit with the buttons, which stay in view however far down the reader is. */}
        {failure && (
          <MessageBar intent="error">
            <MessageBarBody>{errorMessage(failure, t.errors)}</MessageBarBody>
          </MessageBar>
        )}
        {download.error && (
          <MessageBar intent="error">
            <MessageBarBody>{download.error}</MessageBarBody>
          </MessageBar>
        )}
      </div>
      <ConfirmDialog
        open={confirmingDelete}
        title={t.message.confirmDeleteTitle}
        destructive
        confirmLabel={t.message.deleteForever}
        onCancel={() => setConfirmingDelete(false)}
        onConfirm={() => {
          setConfirmingDelete(false)
          remove()
        }}
      >
        {t.message.confirmDeleteBody}
      </ConfirmDialog>
      {message.isPending && <Spinner className={styles.center} label={t.message.loading} />}
      {message.isError && <ErrorState error={message.error} onRetry={() => void message.refetch()} />}
      {message.data && <MessageContent detail={message.data} />}
    </section>
  )
}

function MessageContent({ detail }: { detail: MessageDetail }) {
  const styles = useStyles()
  const ui = useUiStyles()
  const { t, locale } = useI18n()
  const { message, body } = detail
  const { shown, files } = useMemo(() => splitAttachments(body ?? {}), [body])
  const [askedRemote, setAskedRemote] = useState(false)
  const { data: inlineImages, isPlaceholderData } = useInlineImages(message.folder, message.uid, shown, askedRemote)
  const unavailable = inlineImages ? shown.filter((a) => !inlineImages.has(a.contentId ?? '')) : []
  const sender = message.from[0]
  return (
    <>
      <header className={styles.header}>
        <h2 className={styles.subject}>{message.subject || t.common.noSubject}</h2>
        <div className={styles.sender}>
          <Avatar aria-hidden className={styles.avatar} name={sender ? sender.name || sender.email : undefined} color="colorful" size={48} />
          <div className={styles.people}>
            <div className={styles.top}>
              <Body1Strong className={styles.from}>
                <span className={ui.visuallyHidden}>{t.message.from}: </span>
                {formatAddresses(message.from, t.mail.unknownSender)}
                {/* One sender with a name: the address says who it really is. */}
                {message.from.length === 1 && sender?.name && <span className={styles.address}> &lt;{sender.email}&gt;</span>}
              </Body1Strong>
              <Caption1 className={mergeClasses(ui.muted, ui.numeric)}>{formatFullDate(message.internalDate, locale)}</Caption1>
            </div>
            <Caption1 className={ui.muted}>
              {t.message.to}: {formatAddresses(message.to, t.mail.unknownSender)}
            </Caption1>
            {body?.cc && body.cc.length > 0 && (
              <Caption1 className={ui.muted}>
                {t.message.cc}: {formatAddresses(body.cc, t.mail.unknownSender)}
              </Caption1>
            )}
          </div>
        </div>
        <AttachmentDownloads folder={message.folder} uid={message.uid} files={[...unavailable, ...files]} />
      </header>
      <DeliveryStatus delivery={message.delivery} />
      {detail.bodyTooLarge && <Notice text={t.message.tooLarge} />}
      {detail.bodyMissing && <Notice text={t.message.missing} />}
      {body && (
        <MessageBody
          body={body}
          inlineImages={inlineImages}
          // Together with the new links, so the message reloads once.
          showRemoteImages={askedRemote && !isPlaceholderData}
          onShowRemoteImages={() => setAskedRemote(true)}
        />
      )}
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
  const { t } = useI18n()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  async function start(): Promise<void> {
    setBusy(true)
    setError(undefined)
    try {
      openDownload(await rawLink(folder, uid))
    } catch {
      setError(t.message.downloadFailed)
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, start: () => void start() }
}
