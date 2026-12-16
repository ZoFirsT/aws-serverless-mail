import { Button, Caption1, ProgressBar, Text, makeStyles, tokens } from '@fluentui/react-components'
import { Attach16Regular, Dismiss16Regular } from '@fluentui/react-icons'
import { type AttachedFile, formatFileSize } from './attachments'

const useStyles = makeStyles({
  list: { display: 'grid', gap: tokens.spacingVerticalXS, margin: 0, padding: 0, listStyleType: 'none' },
  item: {
    display: 'grid',
    gridTemplateColumns: 'auto minmax(0, 1fr) auto auto',
    alignItems: 'center',
    columnGap: tokens.spacingHorizontalS,
    padding: `${tokens.spacingVerticalXXS} ${tokens.spacingHorizontalS}`,
    borderRadius: tokens.borderRadiusMedium,
    backgroundColor: tokens.colorNeutralBackground3,
  },
  name: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  muted: { color: tokens.colorNeutralForeground3 },
  failed: { gridColumn: '2 / -1', color: tokens.colorPaletteRedForeground1 },
  progress: { gridColumn: '2 / -1' },
})

interface AttachmentListProps {
  readonly files: readonly AttachedFile[]
  readonly onRemove: (key: string) => void
}

/** The files going with the message, each with its upload's progress and a way to take it off. */
export function AttachmentList({ files, onRemove }: AttachmentListProps) {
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
            <Caption1 className={styles.muted}>{formatFileSize(file.size)}</Caption1>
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
            {upload?.state === 'failed' && <Caption1 className={styles.failed}>{upload.error}</Caption1>}
          </li>
        )
      })}
    </ul>
  )
}
