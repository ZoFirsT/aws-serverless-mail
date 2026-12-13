import { Button, MessageBar, MessageBarActions, MessageBarBody, makeStyles } from '@fluentui/react-components'
import { useMemo, useState } from 'react'
import type { MessageBody as Body } from '../api/types'
import { buildSrcdoc } from './srcdoc'

/** Mail HTML that would load something from the internet when shown. */
const REMOTE_IMAGE = /<img\b[^>]*\bsrc\s*=\s*["']?\s*https?:/i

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
  const [showImages, setShowImages] = useState(false)
  const hasRemoteImages = Boolean(body.html && REMOTE_IMAGE.test(body.html))
  const srcdoc = useMemo(() => buildSrcdoc({ html: body.html, text: body.text }, showImages), [body, showImages])
  return (
    <>
      {hasRemoteImages && !showImages && (
        <MessageBar intent="info">
          <MessageBarBody>Remote images are blocked to protect your privacy.</MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={() => setShowImages(true)}>
              Show images
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
      <iframe
        title="Message content"
        className={styles.frame}
        sandbox="allow-popups allow-popups-to-escape-sandbox"
        referrerPolicy="no-referrer"
        srcDoc={srcdoc}
      />
    </>
  )
}
