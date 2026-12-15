import {
  Body1,
  Button,
  Caption1,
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
  Dismiss20Regular,
} from '@fluentui/react-icons'
import { useState } from 'react'
import { useMe, useMessage, useRawLink } from '../api/queries'
import { useCompose } from '../compose/ComposeContext'
import { forwardDraft, replyDraft } from '../compose/draft'
import type { MessageDetail } from '../api/types'
import { openDownload } from '../browser'
import { ErrorState } from './ErrorState'
import { formatAddresses, formatFullDate, formatSize } from './format'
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
  const detail = message.data
  const canWrite = detail !== undefined && me.data !== undefined

  return (
    <section className={styles.view} aria-label="Reading pane">
      <Toolbar aria-label="Message actions">
        <Button
          appearance="subtle"
          icon={<ArrowReply20Regular />}
          disabled={!canWrite}
          onClick={() => detail && me.data && compose(replyDraft(detail, me.data.email, false))}
        >
          Reply
        </Button>
        <Button
          appearance="subtle"
          icon={<ArrowReplyAll20Regular />}
          disabled={!canWrite}
          onClick={() => detail && me.data && compose(replyDraft(detail, me.data.email, true))}
        >
          Reply all
        </Button>
        <Button appearance="subtle" icon={<ArrowForward20Regular />} disabled={!detail} onClick={() => detail && compose(forwardDraft(detail))}>
          Forward
        </Button>
        <Button appearance="subtle" icon={<ArrowDownload20Regular />} disabled={download.busy} onClick={download.start}>
          Download original
        </Button>
        <Button appearance="subtle" icon={<Dismiss20Regular />} aria-label="Close message" onClick={onClose} />
      </Toolbar>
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
