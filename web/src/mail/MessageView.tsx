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
import { useFolders, useIdentities, useInlineImages, useMe, useMessage, useRawLink } from '../api/queries'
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
import { folderLabel, useI18n } from '../i18n/useI18n'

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
    <section className={styles.view} aria-label={t.message.readingPane}>
      <Toolbar aria-label={t.message.actions}>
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
            {t.message.editDraft}
          </Button>
        ) : (
          <>
            <Button
              appearance="subtle"
              icon={<ArrowReply20Regular />}
              disabled={!canWrite}
              onClick={() => detail && me.data && compose(replyDraft(detail, mine, false, t.compose, locale))}
            >
              {t.message.reply}
            </Button>
            <Button
              appearance="subtle"
              icon={<ArrowReplyAll20Regular />}
              disabled={!canWrite}
              onClick={() => detail && me.data && compose(replyDraft(detail, mine, true, t.compose, locale))}
            >
              {t.message.replyAll}
            </Button>
            <Button
              appearance="subtle"
              icon={<ArrowForward20Regular />}
              disabled={!detail}
              onClick={() => detail && compose(forwardDraft(detail, t.compose, locale))}
            >
              {t.message.forward}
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
          {unread ? t.message.markRead : t.message.markUnread}
        </Button>
        <Button
          appearance="subtle"
          icon={flagged ? <FlagOff20Regular /> : <Flag20Regular />}
          aria-pressed={flagged}
          disabled={!detail}
          disabledFocusable={busy}
          onClick={() => setFlagsTo({ flagged: !flagged })}
        >
          {t.message.flag}
        </Button>
        <Menu>
          <MenuTrigger disableButtonEnhancement>
            <Button appearance="subtle" icon={<FolderArrowRight20Regular />} disabled={!detail || !folders.data} disabledFocusable={busy}>
              {t.message.moveTo}
            </Button>
          </MenuTrigger>
          <MenuPopover>
            <MenuList>
              {folders.data
                ?.filter((f) => f.id !== folder)
                .map((f) => (
                  <MenuItem key={f.id} onClick={() => moveTo(f.id)}>
                    {folderLabel(t, f)}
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
          {deletesForGood ? t.message.deleteForever : t.message.delete}
        </Button>
        <Button appearance="subtle" icon={<ArrowDownload20Regular />} disabled={download.busy} onClick={download.start}>
          {t.message.downloadOriginal}
        </Button>
        <Button appearance="subtle" icon={<Dismiss20Regular />} aria-label={t.message.closeMessage} onClick={onClose} />
      </Toolbar>
      {failure && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(failure, t.errors)}</MessageBarBody>
        </MessageBar>
      )}
      <ConfirmDialog
        open={confirmingDelete}
        title={t.message.confirmDeleteTitle}
        confirmLabel={t.message.deleteForever}
        onCancel={() => setConfirmingDelete(false)}
        onConfirm={() => {
          setConfirmingDelete(false)
          remove()
        }}
      >
        {t.message.confirmDeleteBody}
      </ConfirmDialog>
      {download.error && (
        <MessageBar intent="error">
          <MessageBarBody>{download.error}</MessageBarBody>
        </MessageBar>
      )}
      {message.isPending && <Spinner className={styles.center} label={t.message.loading} />}
      {message.isError && <ErrorState error={message.error} onRetry={() => void message.refetch()} />}
      {message.data && <MessageContent detail={message.data} />}
    </section>
  )
}

function MessageContent({ detail }: { detail: MessageDetail }) {
  const styles = useStyles()
  const { t, locale } = useI18n()
  const { message, body } = detail
  const { shown, files } = useMemo(() => splitAttachments(body ?? {}), [body])
  const [askedRemote, setAskedRemote] = useState(false)
  const { data: inlineImages, isPlaceholderData } = useInlineImages(message.folder, message.uid, shown, askedRemote)
  const unavailable = inlineImages ? shown.filter((a) => !inlineImages.has(a.contentId ?? '')) : []
  return (
    <>
      <header className={styles.header}>
        <Title3 as="h2">{message.subject || t.common.noSubject}</Title3>
        <Body1>
          {t.message.from}: {formatAddresses(message.from, t.mail.unknownSender)}
        </Body1>
        <Caption1 className={styles.muted}>
          {t.message.to}: {formatAddresses(message.to, t.mail.unknownSender)}
        </Caption1>
        {body?.cc && body.cc.length > 0 && (
          <Caption1 className={styles.muted}>
            {t.message.cc}: {formatAddresses(body.cc, t.mail.unknownSender)}
          </Caption1>
        )}
        <Caption1 className={styles.muted}>{formatFullDate(message.internalDate, locale)}</Caption1>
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
