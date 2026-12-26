import {
  Button,
  Caption1,
  DrawerBody,
  DrawerFooter,
  DrawerHeader,
  DrawerHeaderTitle,
  Field,
  Input,
  MessageBar,
  MessageBarBody,
  OverlayDrawer,
  Select,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Attach20Regular, Dismiss24Regular, Send20Regular } from '@fluentui/react-icons'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { useIdentities } from '../api/queries'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { ReturnFocus } from '../ui/ReturnFocus'
import { AttachmentList } from './AttachmentList'
import { attachmentsOf, savedRequestOf } from './attachments'
import { CopyFields } from './CopyFields'
import { type Draft, type SendAddress, type SendRequest, senderLabel, toDraftRequest, toSendRequest } from './draft'
import { type MessageBody, RichTextEditor } from './RichTextEditor'
import { useAttachments } from './useAttachments'
import { AUTOSAVE_MS, AUTOSAVE_WITH_FILES_MS, type SaveState, useDraftSaver } from './useDraftSaver'
import { useI18n } from '../i18n/useI18n'
import { rail } from '../design/tokens'
import type { Messages } from '../i18n/messages'

/** The sender keeps the Sent copy a moment after the API queues the message. */
const SENT_REFRESH_MS = 3000

const useStyles = makeStyles({
  drawer: { '--fui-Drawer--size': '720px', maxWidth: '100%' },
  // Navy, like the folders: the window the writer is in cannot be mistaken for the mail under it.
  header: {
    backgroundColor: rail.background,
    color: rail.foregroundStrong,
    // Named twice over, or the drawer's own recipe (design/componentStyles.ts) wins.
    '&.fui-DrawerHeader': { borderBottomStyle: 'none', paddingTop: tokens.spacingVerticalM, paddingBottom: tokens.spacingVerticalM },
    // The theme's indigo is lost on navy: the close button's ring and icon take light colors.
    '--colorStrokeFocus2': rail.focus,
    '--colorNeutralForeground2BrandHover': rail.foregroundStrong,
    '--colorNeutralForeground2BrandPressed': rail.foregroundStrong,
    '& h2': { fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400, fontWeight: tokens.fontWeightSemibold },
    '& button': { color: rail.foregroundStrong },
    '& button:hover': { color: rail.foregroundStrong, backgroundColor: rail.hover },
  },
  // The message takes whatever height the fields above it leave.
  body: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalXXS },
  // One field a line, its name beside it, as on an envelope.
  // On a phone the names take less of the line, and the fields more.
  row: { gridTemplateColumns: '80px minmax(0, 1fr)', flexShrink: 0, '@media (max-width: 480px)': { gridTemplateColumns: '64px minmax(0, 1fr)' } },
  footer: { justifyContent: 'flex-start', alignItems: 'center', flexWrap: 'wrap', rowGap: tokens.spacingVerticalS },
  send: { minWidth: '112px' },
  status: { color: tokens.colorNeutralForeground3, marginInlineStart: tokens.spacingHorizontalS },
  // Read by screen readers only: a failed save is announced, routine saves are not.
  announce: {
    position: 'absolute',
    width: '1px',
    height: '1px',
    overflow: 'hidden',
    clipPath: 'inset(50%)',
    whiteSpace: 'nowrap',
  },
})

/** A quiet line under the form; the reason a draft is not saved shows when the user closes it. */
function saveStatus(state: SaveState, words: Messages['compose']): string {
  switch (state.kind) {
    case 'saving':
      return words.savingDraft
    case 'saved':
      return words.draftSaved
    case 'waiting':
      return words.notSavedYet
    case 'failed':
      return words.notSaved
    default:
      return ''
  }
}

interface SendResult {
  readonly id: string
  readonly messageId: string
}

function useSendMessage() {
  const api = useApi()
  const client = useQueryClient()
  const refresh = () => {
    void client.invalidateQueries({ queryKey: ['folders'] })
    void client.invalidateQueries({ queryKey: ['messages', 'sent'] })
  }
  // One key per message as sent: a retry of it after a lost answer is answered, not sent again,
  // and a message edited since is a new one, with a new key.
  const attempt = useRef<{ body: string; key: string } | undefined>(undefined)
  return useMutation({
    mutationFn: async (request: SendRequest) => {
      const body = JSON.stringify(request)
      if (attempt.current?.body !== body) {
        attempt.current = { body, key: crypto.randomUUID() }
      }
      return (await api.send<SendResult>('POST', '/api/send', request, { idempotencyKey: attempt.current.key })).data
    },
    onSuccess: () => {
      refresh()
      setTimeout(refresh, SENT_REFRESH_MS)
    },
  })
}

interface ComposeDrawerProps {
  /** The draft the drawer opened with; edits are kept here until sent or discarded. */
  readonly initial: Draft
  /** My mailbox address: the default sender, and the only one if the identities cannot load. */
  readonly from: string
  /** Closes the drawer; savedDraft says what was written is kept in Drafts. */
  readonly onClose: (savedDraft?: boolean) => void
  readonly onSent: () => void
}

type DraftField = 'to' | 'cc' | 'bcc' | 'subject'


/**
 * Writes and sends one message, as HTML and plain text, from my mailbox or an
 * alias that forwards to it. What is written is kept in Drafts as it changes
 * and when the drawer closes; a sent or discarded message leaves no draft.
 */
export function ComposeDrawer({ initial, from, onClose, onSent }: ComposeDrawerProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const words = t.compose
  const send = useSendMessage()
  const identities = useIdentities()
  const [chosenSender, setChosenSender] = useState<string | undefined>()
  const senders = senderOptions(from, identities.data?.map((i) => i.address))
  // A saved draft keeps its sender; a reply goes out from the address it came to, when that is mine.
  const sender =
    chosenSender ?? senders.find((a) => a === initial.from) ?? senders.find((a) => initial.receivedAs?.includes(a)) ?? from
  const name = identities.data?.[0]?.name
  const me: SendAddress = name ? { address: sender, name } : { address: sender }
  const [draft, setDraft] = useState(initial)
  const [problem, setProblem] = useState<string | undefined>()
  const [asking, setAsking] = useState<'discard' | 'close' | undefined>()
  const files = useAttachments(initial.attachments, initial.forwardOf)
  const fileInput = useRef<HTMLInputElement>(null)
  const attachButton = useRef<HTMLButtonElement>(null)
  const toField = useRef<HTMLInputElement>(null)
  // A message starts where it needs writing: in To while nobody is addressed
  // (new, forward), else in the message (a reply, a saved draft with recipients).
  const startsInTo = initial.to.trim() === ''
  // Fluent's drawer puts focus on its first focusable element (Close) and does
  // not honour autoFocus. This effect runs after the drawer's, being its parent.
  // The editor focuses itself, after the drawer too.
  useEffect(() => {
    if (startsInTo) {
      toField.current?.focus()
    }
  }, [startsInTo])
  const [notSaved, setNotSaved] = useState('')
  const [closing, setClosing] = useState(false)
  // Escape and a click can both close; only the first one saves.
  const closingNow = useRef(false)
  // Any change, even one undone later, is saved: an earlier save may hold what was undone.
  // The editor tidies the opening text, so only a change made in it counts.
  const [touched, setTouched] = useState(false)
  // A draft keeps its files (#86): the uploads done, and the parts it takes from another message or its last save.
  const asDraft = touched ? toDraftRequest(draft, me, words) : undefined
  const pending = asDraft && 'request' in asDraft ? { request: { ...asDraft.request, ...attachmentsOf(files.files, files.forwardOf) } } : asDraft
  const saver = useDraftSaver(pending, initial.savedUid, {
    delayMs: files.files.length > 0 ? AUTOSAVE_WITH_FILES_MS : AUTOSAVE_MS,
    onSaved: (view, request) => {
      const saved = view.attachments ?? []
      return files.rebase(view.uid, request, saved) ? savedRequestOf(request, view.uid, saved) : undefined
    },
  })
  const failed = saver.state.kind === 'failed' ? saver.state.reason : undefined

  const set = (field: DraftField) => (_: unknown, data: { value: string }) => {
    setTouched(true)
    setDraft((d) => ({ ...d, [field]: data.value }))
  }
  const setBody = (body: MessageBody) => {
    setTouched(true)
    setDraft((d) => ({ ...d, text: body.text, html: body.html }))
  }
  const chooseSender = (address: string) => {
    setTouched(true)
    setChosenSender(address)
  }

  /** Closing keeps what was written in Drafts, or asks when it cannot be saved. */
  async function requestClose(): Promise<void> {
    if (send.isPending || closingNow.current) {
      return
    }
    if (!touched) {
      onClose()
      return
    }
    closingNow.current = true
    setClosing(true)
    const reason = await saver.flush()
    closingNow.current = false
    setClosing(false)
    if (reason === undefined) {
      onClose(true)
    } else {
      setNotSaved(reason)
      setAsking('close')
    }
  }

  function requestDiscard(): void {
    if (send.isPending) {
      return
    }
    if (touched || initial.savedUid !== undefined) {
      setAsking('discard')
    } else {
      onClose()
    }
  }

  async function discard(): Promise<void> {
    setAsking(undefined)
    try {
      await saver.discard()
      onClose()
    } catch (error) {
      setProblem(errorMessage(error, t.errors))
    }
  }

  async function submit(): Promise<void> {
    const result = toSendRequest(draft, me, words)
    if ('error' in result) {
      setProblem(result.error)
      return
    }
    if (files.uploading) {
      setProblem(words.waitForUploads)
      return
    }
    if (files.failed) {
      setProblem(words.removeFailedUploads)
      return
    }
    setProblem(undefined)
    // A save under way may replace the draft whose parts the files are: wait
    // for it, stop the next, and name the files as they are then.
    await saver.hold()
    const { files: now, forwardOf } = files.latest()
    send.mutate({ ...result.request, ...attachmentsOf(now, forwardOf) }, {
      onError: () => saver.release(),
      onSuccess: () => {
        // The message is sent; a draft left behind would only be clutter.
        saver.discard().catch(() => undefined)
        onSent()
      },
    })
  }

  // Each says what to fix: the files picked, and the message as sent.
  const errors = [files.problem, problem ?? (send.isError ? errorMessage(send.error, t.errors) : undefined)].filter((e) => e !== undefined)
  return (
    <OverlayDrawer position="end" size="large" className={styles.drawer} open onOpenChange={(_, data) => !data.open && void requestClose()}>
      {/* After Send or Close, focus goes back to what opened the message. */}
      <ReturnFocus />
      <DrawerHeader className={styles.header}>
        <DrawerHeaderTitle
          action={
            <Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} disabledFocusable={closing} onClick={() => void requestClose()} />
          }
        >
          {words.titles[initial.kind]}
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Field
          className={styles.row}
          orientation="horizontal"
          label={words.from}
          hint={identities.data && !name ? words.noSenderName : undefined}
          // Only while nothing loaded: after a failed refetch the name and aliases are still here.
          validationState={identities.isLoadingError ? 'warning' : 'none'}
          validationMessage={identities.isLoadingError ? words.aliasesFailed : undefined}
        >
          {/* Waits for the list, so a reply's sender does not change under the user. */}
          <Select appearance="underline" value={sender} disabled={identities.isPending} onChange={(_, data) => chooseSender(data.value)}>
            {senders.map((address) => (
              <option key={address} value={address}>
                {senderLabel(address, name)}
              </option>
            ))}
          </Select>
        </Field>
        <Field className={styles.row} orientation="horizontal" label={words.to}>
          <Input appearance="underline" ref={toField} value={draft.to} onChange={set('to')} autoComplete="off" spellCheck={false} />
        </Field>
        <CopyFields cc={draft.cc} bcc={draft.bcc} onChange={set} />
        <Field className={styles.row} orientation="horizontal" label={words.subject}>
          <Input appearance="underline" value={draft.subject} onChange={set('subject')} />
        </Field>
        <RichTextEditor
          initialText={initial.text}
          initialHtml={initial.kind === 'draft' ? initial.html : undefined}
          autoFocus={!startsInTo}
          onChange={setBody}
        />
        <AttachmentList
          files={files.files}
          onRetry={files.retry}
          onRemove={(key) => {
            files.remove(key)
            // The removed file's button is gone; focus goes back to attaching.
            attachButton.current?.focus()
          }}
        />
        {errors.map((error) => (
          <MessageBar key={error} intent="error" politeness="assertive">
            <MessageBarBody>{error}</MessageBarBody>
          </MessageBar>
        ))}
      </DrawerBody>
      <DrawerFooter className={styles.footer}>
        <Button
          className={styles.send}
          appearance="primary"
          icon={<Send20Regular />}
          disabled={send.isPending || identities.isPending || closing || files.uploading}
          onClick={() => void submit()}
        >
          {send.isPending ? words.sending : words.send}
        </Button>
        <Button
          ref={attachButton}
          icon={<Attach20Regular />}
          disabled={send.isPending}
          disabledFocusable={closing}
          onClick={() => fileInput.current?.click()}
        >
          {words.attach}
        </Button>
        <input
          ref={fileInput}
          type="file"
          multiple
          hidden
          aria-label={words.filesToAttach}
          onChange={(event) => {
            files.add([...(event.target.files ?? [])])
            // The same file can be picked again after it was taken off.
            event.target.value = ''
          }}
        />
        <Button disabled={send.isPending} disabledFocusable={closing} onClick={requestDiscard}>
          {words.discard}
        </Button>
        <Caption1 className={styles.status}>{saveStatus(saver.state, words)}</Caption1>
        <span role="status" className={styles.announce}>
          {failed && words.notSavedBecause(failed)}
        </span>
      </DrawerFooter>
      <ConfirmDialog
        open={asking === 'discard'}
        title={words.discardTitle}
        destructive
        confirmLabel={words.discard}
        onCancel={() => setAsking(undefined)}
        onConfirm={() => void discard()}
      >
        {words.discardBody}
      </ConfirmDialog>
      <ConfirmDialog
        open={asking === 'close'}
        title={words.closeUnsavedTitle}
        confirmLabel={t.common.close}
        onCancel={() => setAsking(undefined)}
        onConfirm={() => {
          setAsking(undefined)
          onClose()
        }}
      >
        {words.closeUnsavedBody(notSaved)}
      </ConfirmDialog>
    </OverlayDrawer>
  )
}

/** My mailbox first, then the identities the API lists, each once. */
function senderOptions(mailbox: string, listed: readonly string[] = []): string[] {
  return [...new Set([mailbox.toLowerCase(), ...listed.map((a) => a.toLowerCase())])]
}
