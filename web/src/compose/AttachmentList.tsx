import { Button, Caption1, ProgressBar, Text, makeStyles, tokens } from '@fluentui/react-components'
import { ArrowClockwise16Regular, Attach16Regular, Dismiss16Regular, ErrorCircle16Regular } from '@fluentui/react-icons'
import { formatSize } from '../mail/format'
import type { AttachedFile } from './attachments'

const useStyles = makeStyles({
  list: { display: 'grid', gap: tokens.spacingVerticalXS, margin: 0, padding: 0, listStyleType: 'none' },
  item: {
    display: 'grid',
    gridTemplateColumns: 'auto minmax(0, 1fr) auto auto auto',
    alignItems: 'center',
    columnGap: tokens.spacingHorizontalS,
    padding: `${tokens.spacingVerticalXXS} ${tokens.spacingHorizontalS}`,
    borderRadius: tokens.borderRadiusMedium,
    backgroundColor: tokens.colorNeutralBackground3,
  },
  name: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  muted: { color: tokens.colorNeutralForeground3 },
  failed: {
    gridColumn: '2 / -1',
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalXS,
    color: tokens.colorPaletteRedForeground1,
  },
  progress: { gridColumn: '2 / -1' },
})

interface AttachmentListProps {
  readonly files: readonly AttachedFile[]
  readonly onRemove: (key: string) => void
  readonly onRetry: (key: string) => void
}

/** The files going with the message, each with its upload's progress and a way to take it off. */
export function AttachmentList({ files, onRemove, onRetry }: AttachmentListProps) {
  const styles = useStyles()
  if (files.length === 0) {
    return null
  }
  return (
    <ul className={styles.list} aria-label="Attachments">
      {files.map((file) => {
        const upload = file.source.kind === 'upload' ? file.source : undefined
        return (
          <li key={file.key} className={styles.item}>
            <Attach16Regular aria-hidden />
            <Text className={styles.name} title={file.filename}>
              {file.filename}
            </Text>
            <Caption1 className={styles.muted}>{formatSize(file.size)}</Caption1>
            {upload?.state === 'failed' ? (
              <Button
                appearance="subtle"
                size="small"
                icon={<ArrowClockwise16Regular />}
                aria-label={`Upload ${file.filename} again`}
                onClick={() => onRetry(file.key)}
              />
            ) : (
              <span />
            )}
            <Button
              appearance="subtle"
              size="small"
              icon={<Dismiss16Regular />}
              aria-label={`Remove ${file.filename}`}
              onClick={() => onRemove(file.key)}
            />
            {upload?.state === 'uploading' && (
              <ProgressBar className={styles.progress} value={upload.progress} aria-label={`Uploading ${file.filename}`} />
            )}
            {upload?.state === 'failed' && (
              <Caption1 className={styles.failed} role="alert">
                <ErrorCircle16Regular aria-hidden /> {file.filename}: {upload.error}
              </Caption1>
            )}
          </li>
        )
      })}
    </ul>
  )
}
