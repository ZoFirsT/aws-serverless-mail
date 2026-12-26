import { Button, MessageBar, MessageBarActions, MessageBarBody, makeStyles } from '@fluentui/react-components'
import { useMemo } from 'react'
import type { MessageBody as Body } from '../api/types'
import { buildSrcdoc, hasRemoteContent, type InlineImages } from './srcdoc'
import { useI18n } from '../i18n/useI18n'

const useStyles = makeStyles({
  frame: { flexGrow: 1, flexShrink: 0, width: '100%', minHeight: 'min(360px, 50vh)', border: 'none', backgroundColor: '#fff' },
})

interface MessageBodyProps {
  readonly body: Body
  /** Links to the images that the message shows in its text. */
  readonly inlineImages?: InlineImages
  readonly showRemoteImages: boolean
  readonly onShowRemoteImages: () => void
}

/**
 * The message in a sandboxed iframe: no scripts, no same-origin access, links
 * may open new tabs. Remote images stay blocked until the reader asks, so
 * opening a message does not tell the sender it was read.
 */
export function MessageBody({ body, inlineImages, showRemoteImages, onShowRemoteImages }: MessageBodyProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const hasRemoteImages = useMemo(() => Boolean(body.html && hasRemoteContent(body.html)), [body.html])
  const srcdoc = useMemo(
    () => buildSrcdoc({ html: body.html, text: body.text }, showRemoteImages, inlineImages),
    [body, showRemoteImages, inlineImages],
  )
  return (
    <>
      {hasRemoteImages && !showRemoteImages && (
        <MessageBar intent="info">
          <MessageBarBody>{t.message.remoteImagesBlocked}</MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={onShowRemoteImages}>
              {t.message.showImages}
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
      <iframe
        title={t.message.content}
        className={styles.frame}
        sandbox="allow-popups allow-popups-to-escape-sandbox"
        referrerPolicy="no-referrer"
        srcDoc={srcdoc}
      />
    </>
  )
}
