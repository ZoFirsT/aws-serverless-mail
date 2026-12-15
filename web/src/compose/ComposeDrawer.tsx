import {
  Button,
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
import { Dismiss24Regular, Send20Regular } from '@fluentui/react-icons'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { useIdentities } from '../api/queries'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { type Draft, type SendRequest, toSendRequest } from './draft'
import { type MessageBody, RichTextEditor } from './RichTextEditor'

/** The sender keeps the Sent copy a moment after the API queues the message. */
const SENT_REFRESH_MS = 3000

const useStyles = makeStyles({
  body: { display: 'grid', gap: tokens.spacingVerticalM, alignContent: 'start' },
  footer: { justifyContent: 'flex-start' },
})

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
  return useMutation({
    mutationFn: async (request: SendRequest) => (await api.send<SendResult>('POST', '/api/send', request)).data,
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
  readonly onClose: () => void
  readonly onSent: () => void
}

type DraftField = 'to' | 'cc' | 'bcc' | 'subject'

const TITLES: Readonly<Record<Draft['kind'], string>> = { new: 'New message', reply: 'Reply', forward: 'Forward' }

const FIELDS: readonly DraftField[] = ['to', 'cc', 'bcc', 'subject']

/** Writes and sends one message, as HTML and plain text, from my mailbox or an alias that forwards to it. */
export function ComposeDrawer({ initial, from, onClose, onSent }: ComposeDrawerProps) {
  const styles = useStyles()
  const send = useSendMessage()
  const identities = useIdentities()
  const [chosenSender, setChosenSender] = useState<string | undefined>()
  const senders = senderOptions(from, identities.data?.map((i) => i.address))
  // A reply goes out from the address it came to, when that is mine.
  const sender = chosenSender ?? senders.find((a) => initial.receivedAs?.includes(a)) ?? from
  const [draft, setDraft] = useState(initial)
  const [problem, setProblem] = useState<string | undefined>()
  const [confirming, setConfirming] = useState(false)
  // The editor tidies the opening text, so only a change made in it counts.
  const [bodyEdited, setBodyEdited] = useState(false)
  const dirty = bodyEdited || FIELDS.some((f) => draft[f] !== initial[f])

  const set = (field: DraftField) => (_: unknown, data: { value: string }) => setDraft((d) => ({ ...d, [field]: data.value }))
  const setBody = (body: MessageBody) => {
    setBodyEdited(true)
    setDraft((d) => ({ ...d, text: body.text, html: body.html }))
  }

  function requestClose(): void {
    if (send.isPending) {
      return
    }
    if (dirty) {
      setConfirming(true)
    } else {
      onClose()
    }
  }

  function submit(): void {
    const result = toSendRequest(draft, sender)
    if ('error' in result) {
      setProblem(result.error)
      return
    }
    setProblem(undefined)
    send.mutate(result.request, { onSuccess: onSent })
  }

  const error = problem ?? (send.isError ? errorMessage(send.error) : undefined)
  return (
    <OverlayDrawer position="end" size="large" open onOpenChange={(_, data) => !data.open && requestClose()}>
      <DrawerHeader>
        <DrawerHeaderTitle
          action={<Button appearance="subtle" aria-label="Close" icon={<Dismiss24Regular />} onClick={requestClose} />}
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
          <Select value={sender} disabled={identities.isPending} onChange={(_, data) => setChosenSender(data.value)}>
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
        <RichTextEditor initialText={initial.text} autoFocus={initial.kind === 'reply'} onChange={setBody} />
        {error && (
          <MessageBar intent="error" politeness="assertive">
            <MessageBarBody>{error}</MessageBarBody>
          </MessageBar>
        )}
      </DrawerBody>
      <DrawerFooter className={styles.footer}>
        <Button appearance="primary" icon={<Send20Regular />} disabled={send.isPending || identities.isPending} onClick={submit}>
          {send.isPending ? 'Sending' : 'Send'}
        </Button>
        <Button disabled={send.isPending} onClick={requestClose}>
          Discard
        </Button>
      </DrawerFooter>
      <ConfirmDialog
        open={confirming}
        title="Discard this message?"
        confirmLabel="Discard"
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          onClose()
        }}
      >
        What you wrote is not saved.
      </ConfirmDialog>
    </OverlayDrawer>
  )
}

/** My mailbox first, then the identities the API lists, each once. */
function senderOptions(mailbox: string, listed: readonly string[] = []): string[] {
  return [...new Set([mailbox.toLowerCase(), ...listed.map((a) => a.toLowerCase())])]
}
