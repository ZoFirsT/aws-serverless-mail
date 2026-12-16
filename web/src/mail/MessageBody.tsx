import { Button, MessageBar, MessageBarActions, MessageBarBody, makeStyles } from '@fluentui/react-components'
import { useMemo, useState } from 'react'
import type { MessageBody as Body } from '../api/types'
import { buildSrcdoc, hasRemoteContent } from './srcdoc'
import { useI18n } from '../i18n/useI18n'

const useStyles = makeStyles({
  frame: { flexGrow: 1, width: '100%', minHeight: '320px', border: 'none', backgroundColor: '#fff' },
})

/**
 * The message in a sandboxed iframe: no scripts, no same-origin access, links
 * may open new tabs. Remote images stay blocked until the reader asks, so
 * opening a message does not tell the sender it was read.
 */
export function MessageBody({ body }: { body: Body }) {
  const styles = useStyles()
  const { t } = useI18n()
  const [showImages, setShowImages] = useState(false)
  const hasRemoteImages = useMemo(() => Boolean(body.html && hasRemoteContent(body.html)), [body.html])
  const srcdoc = useMemo(() => buildSrcdoc({ html: body.html, text: body.text }, showImages), [body, showImages])
  return (
    <>
      {hasRemoteImages && !showImages && (
        <MessageBar intent="info">
          <MessageBarBody>{t.message.remoteImagesBlocked}</MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={() => setShowImages(true)}>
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
