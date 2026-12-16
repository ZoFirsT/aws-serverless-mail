import { Button, MessageBar, MessageBarBody, makeStyles, tokens } from '@fluentui/react-components'
import { ArrowDownload16Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { ApiError } from '../api/client'
import { useAttachmentLink } from '../api/queries'
import type { Attachment } from '../api/types'
import { openDownload } from '../browser'
import { formatSize } from './format'
import { useI18n } from '../i18n/useI18n'

const useStyles = makeStyles({
  list: { display: 'flex', flexWrap: 'wrap', gap: tokens.spacingHorizontalS, margin: 0, padding: 0, listStyleType: 'none' },
  error: { flexBasis: '100%' },
})

interface AttachmentDownloadsProps {
  readonly folder: string
  readonly uid: number
  readonly files: readonly Attachment[]
}

/** The files of the message being read, each a button that downloads it through a short-lived link. */
export function AttachmentDownloads({ folder, uid, files }: AttachmentDownloadsProps) {
  const styles = useStyles()
  const attachmentLink = useAttachmentLink()
  const { t } = useI18n()
  const [busy, setBusy] = useState<string>()
  const [error, setError] = useState<string>()
  if (files.length === 0) {
    return null
  }

  async function download(file: Attachment, name: string): Promise<void> {
    setBusy(file.part)
    setError(undefined)
    try {
      openDownload(await attachmentLink(folder, uid, file.part))
    } catch (failure) {
      const unreadable = failure instanceof ApiError && failure.code === 'cannot_extract'
      setError(
        unreadable ? t.message.partTooComplex(name) : t.message.downloadPartFailed(name),
      )
    } finally {
      setBusy(undefined)
    }
  }

  return (
    <ul className={styles.list} aria-label={t.message.attachments}>
      {files.map((file) => {
        const name = file.filename || file.contentType
        const size = formatSize(file.size)
        return (
          <li key={file.part}>
            <Button
              size="small"
              icon={<ArrowDownload16Regular />}
              aria-label={t.message.download(name, size)}
              disabled={busy === file.part}
              onClick={() => void download(file, name)}
            >
              {name} ({size})
            </Button>
          </li>
        )
      })}
      {error && (
        <li className={styles.error}>
          <MessageBar intent="error">
            <MessageBarBody>{error}</MessageBarBody>
          </MessageBar>
        </li>
      )}
    </ul>
  )
}
