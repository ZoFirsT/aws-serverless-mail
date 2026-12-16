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
import { useRef, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { useIdentities } from '../api/queries'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { AttachmentList } from './AttachmentList'
import { attachmentsOf } from './attachments'
import { type Draft, type SendRequest, toDraftRequest, toSendRequest } from './draft'
import { type MessageBody, RichTextEditor } from './RichTextEditor'
import { useAttachments } from './useAttachments'
import { type SaveState, useDraftSaver } from './useDraftSaver'

/** The sender keeps the Sent copy a moment after the API queues the message. */
const SENT_REFRESH_MS = 3000

const useStyles = makeStyles({
  body: { display: 'grid', gap: tokens.spacingVerticalM, alignContent: 'start' },
  footer: { justifyContent: 'flex-start', alignItems: 'center' },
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
function saveStatus(state: SaveState): string {
  switch (state.kind) {
    case 'saving':
      return 'Saving draft…'
    case 'saved':
      return 'Draft saved'
    case 'waiting':
      return 'Draft not saved yet'
    case 'failed':
      return 'Draft not saved'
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

const TITLES: Readonly<Record<Draft['kind'], string>> = { new: 'New message', reply: 'Reply', forward: 'Forward', draft: 'Draft' }

/**
 * Writes and sends one message, as HTML and plain text, from my mailbox or an
 * alias that forwards to it. What is written is kept in Drafts as it changes
 * and when the drawer closes; a sent or discarded message leaves no draft.
 */
export function ComposeDrawer({ initial, from, onClose, onSent }: ComposeDrawerProps) {
  const styles = useStyles()
  const send = useSendMessage()
  const identities = useIdentities()
  const [chosenSender, setChosenSender] = useState<string | undefined>()
  const senders = senderOptions(from, identities.data?.map((i) => i.address))
  // A saved draft keeps its sender; a reply goes out from the address it came to, when that is mine.
  const sender =
    chosenSender ?? senders.find((a) => a === initial.from) ?? senders.find((a) => initial.receivedAs?.includes(a)) ?? from
  const [draft, setDraft] = useState(initial)
  const [problem, setProblem] = useState<string | undefined>()
  const [asking, setAsking] = useState<'discard' | 'close' | 'files' | undefined>()
  const files = useAttachments(initial.attachments)
  const fileInput = useRef<HTMLInputElement>(null)
  const attachButton = useRef<HTMLButtonElement>(null)
  // Drafts keep the text only (#86): closing with files asks once.
  const filesConfirmed = useRef(false)
  const [notSaved, setNotSaved] = useState('')
  const [closing, setClosing] = useState(false)
  // Escape and a click can both close; only the first one saves.
  const closingNow = useRef(false)
  // Any change, even one undone later, is saved: an earlier save may hold what was undone.
  // The editor tidies the opening text, so only a change made in it counts.
  const [touched, setTouched] = useState(false)
  const saver = useDraftSaver(touched ? toDraftRequest(draft, sender) : undefined, initial.savedUid)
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
    if (files.files.length > 0 && !filesConfirmed.current) {
      setAsking('files')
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
      setProblem(errorMessage(error))
    }
  }

  function submit(): void {
    const result = toSendRequest(draft, sender)
    if ('error' in result) {
      setProblem(result.error)
      return
    }
    if (files.uploading) {
      setProblem('Wait until the files are uploaded.')
      return
    }
    if (files.failed) {
      setProblem('Remove the files that could not be uploaded, then attach them again.')
      return
    }
    setProblem(undefined)
    send.mutate({ ...result.request, ...attachmentsOf(files.files, initial.forwardOf) }, {
      onSuccess: () => {
        // The message is sent; a draft left behind would only be clutter.
        saver.discard().catch(() => undefined)
        onSent()
      },
    })
  }

  // Each says what to fix: the files picked, and the message as sent.
  const errors = [files.problem, problem ?? (send.isError ? errorMessage(send.error) : undefined)].filter((e) => e !== undefined)
  return (
    <OverlayDrawer position="end" size="large" open onOpenChange={(_, data) => !data.open && void requestClose()}>
      <DrawerHeader>
        <DrawerHeaderTitle
          action={
            <Button appearance="subtle" aria-label="Close" icon={<Dismiss24Regular />} disabledFocusable={closing} onClick={() => void requestClose()} />
          }
        >
          {TITLES[initial.kind]}
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Field
          label="From"
          hint={identities.isError ? 'Your aliases could not be loaded, so only your own address is offered.' : undefined}
        >
          {/* Waits for the list, so a reply's sender does not change under the user. */}
          <Select value={sender} disabled={identities.isPending} onChange={(_, data) => chooseSender(data.value)}>
            {senders.map((address) => (
              <option key={address} value={address}>
                {address}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="To">
          {/* A reply is ready to address; the user starts above the quote. */}
          <Input value={draft.to} onChange={set('to')} autoComplete="off" spellCheck={false} autoFocus={initial.kind !== 'reply'} />
        </Field>
        <Field label="Cc">
          <Input value={draft.cc} onChange={set('cc')} autoComplete="off" spellCheck={false} />
        </Field>
        <Field label="Bcc" hint="Bcc recipients are not shown to the others.">
          <Input value={draft.bcc} onChange={set('bcc')} autoComplete="off" spellCheck={false} />
        </Field>
        <Field label="Subject">
          <Input value={draft.subject} onChange={set('subject')} />
        </Field>
        <RichTextEditor
          initialText={initial.text}
          initialHtml={initial.kind === 'draft' ? initial.html : undefined}
          autoFocus={initial.kind === 'reply'}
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
          appearance="primary"
          icon={<Send20Regular />}
          disabled={send.isPending || identities.isPending || closing || files.uploading}
          onClick={submit}
        >
          {send.isPending ? 'Sending' : 'Send'}
        </Button>
        <Button
          ref={attachButton}
          icon={<Attach20Regular />}
          disabled={send.isPending}
          disabledFocusable={closing}
          onClick={() => fileInput.current?.click()}
        >
          Attach
        </Button>
        <input
          ref={fileInput}
          type="file"
          multiple
          hidden
          aria-label="Files to attach"
          onChange={(event) => {
            files.add([...(event.target.files ?? [])])
            // The same file can be picked again after it was taken off.
            event.target.value = ''
          }}
        />
        <Button disabled={send.isPending} disabledFocusable={closing} onClick={requestDiscard}>
          Discard
        </Button>
        <Caption1 className={styles.status}>{saveStatus(saver.state)}</Caption1>
        <span role="status" className={styles.announce}>
          {failed && `Draft not saved: ${failed}`}
        </span>
      </DrawerFooter>
      <ConfirmDialog
        open={asking === 'discard'}
        title="Discard this draft?"
        confirmLabel="Discard"
        onCancel={() => setAsking(undefined)}
        onConfirm={() => void discard()}
      >
        What you wrote is deleted, and not kept in Drafts.
      </ConfirmDialog>
      <ConfirmDialog
        open={asking === 'close'}
        title="Close without saving?"
        confirmLabel="Close"
        onCancel={() => setAsking(undefined)}
        onConfirm={() => {
          setAsking(undefined)
          onClose()
        }}
      >
        The draft could not be saved: {notSaved}
      </ConfirmDialog>
      <ConfirmDialog
        open={asking === 'files'}
        title="Close this message?"
        confirmLabel="Close"
        onCancel={() => setAsking(undefined)}
        onConfirm={() => {
          filesConfirmed.current = true
          setAsking(undefined)
          void requestClose()
        }}
      >
        Drafts keep what you wrote, but not the attached files.
      </ConfirmDialog>
    </OverlayDrawer>
  )
}

/** My mailbox first, then the identities the API lists, each once. */
function senderOptions(mailbox: string, listed: readonly string[] = []): string[] {
  return [...new Set([mailbox.toLowerCase(), ...listed.map((a) => a.toLowerCase())])]
}
