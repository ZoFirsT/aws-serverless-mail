import { Caption1, makeStyles, MessageBar, MessageBarBody, Spinner, tokens } from '@fluentui/react-components'
import { MailInbox48Regular } from '@fluentui/react-icons'
import { Fragment, useMemo, useState } from 'react'
import { errorMessage } from '../api/client'
import { useMessages } from '../api/queries'
import { radius } from '../design/tokens'
import { useI18n } from '../i18n/useI18n'
import { EmptyState } from '../ui/EmptyState'
import { useUiStyles } from '../ui/styles'
import { BulkBar } from './BulkBar'
import { ErrorState } from './ErrorState'
import { focusMessageList, MESSAGE_LIST_ID } from './listFocus'
import { newestFirst } from './listOrder'
import { MessageList } from './MessageList'
import { type BulkChange, type BulkOutcome, useBulkActions } from './useBulkActions'

/** Folders the platform empties of mail older than 30 days (backend internal/purge). */
const PURGED_FOLDERS: readonly string[] = ['trash', 'junk']

const useStyles = makeStyles({
  note: {
    margin: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalS} 0`,
    padding: `${tokens.spacingVerticalXS} ${tokens.spacingHorizontalM}`,
    color: tokens.colorNeutralForeground3,
    backgroundColor: tokens.colorNeutralBackground3,
    borderRadius: radius.medium,
  },
  loading: { padding: tokens.spacingVerticalXXL },
})

interface FolderMessagesProps {
  readonly folder: string
  readonly label: string
  readonly selectedUid?: number
  readonly onOpen: (uid: number) => void
  /** The open message was moved or deleted with others: close it. */
  readonly onOpenLeft: () => void
}

/** A folder's messages, with boxes to act on several at once (#75). */
export function FolderMessages({ folder, label, selectedUid, onOpen, onOpenLeft }: FolderMessagesProps) {
  const styles = useStyles()
  const ui = useUiStyles()
  const { t } = useI18n()
  const messages = useMessages(folder)
  const bulk = useBulkActions(folder)
  const [checked, setChecked] = useState<ReadonlySet<number>>(() => new Set())
  const [outcome, setOutcome] = useState<BulkOutcome>()
  // Whether the reader changed the selection last, so its count is the news.
  const [selecting, setSelecting] = useState(false)

  // A new selection starts afresh: the last result no longer applies.
  const select = (next: (previous: ReadonlySet<number>) => ReadonlySet<number>) => {
    setOutcome(undefined)
    setSelecting(true)
    setChecked(next)
  }
  const run = (uids: readonly number[], change: BulkChange) => {
    setOutcome(undefined)
    setSelecting(false)
    bulk.mutate(
      { uids, change },
      {
        onSuccess: (result) => {
          setOutcome(result)
          setChecked((previous) => new Set([...previous].filter((uid) => !result.left.includes(uid))))
          if (selectedUid !== undefined && result.left.includes(selectedUid)) {
            onOpenLeft()
          }
          if (result.left.length > 0) {
            focusMessageList()
          }
        },
      },
    )
  }

  const pages = messages.data?.pages
  const all = useMemo(() => newestFirst(pages?.flatMap((page) => page.messages) ?? []), [pages])
  // Only rows still in the list count as checked.
  const checkedRows = all.filter((m) => checked.has(m.uid))
  const checkedUids = checkedRows.map((m) => m.uid)
  const news = selecting ? t.bulk.selected(checkedUids.length) : outcome && outcome.done.length > 0 ? t.bulk.done(outcome.done.length) : ''

  // The region stays in place (by its key) whatever the list shows: a screen
  // reader says what changes in a region, not one that comes with its text.
  const status = (
    <Fragment key="status">
      <div role="status" className={ui.visuallyHidden}>
        {news}
      </div>
      {outcome && outcome.failed.length > 0 && (
        <MessageBar intent={outcome.error ? 'error' : 'warning'}>
          <MessageBarBody role="alert">
            {t.bulk.failed(outcome.failed.length)}
            {outcome.error && ` ${errorMessage(outcome.error, t.errors)}`}
          </MessageBarBody>
        </MessageBar>
      )}
    </Fragment>
  )

  if (messages.isPending) {
    return <Spinner className={styles.loading} label={t.mail.loadingMessages} />
  }
  if (!messages.data) {
    return <ErrorState error={messages.error} onRetry={() => void messages.refetch()} />
  }
  if (all.length === 0) {
    return (
      <>
        {status}
        {/* Focus lands here when the last messages are moved or deleted. */}
        <EmptyState id={MESSAGE_LIST_ID} tabIndex={-1} fill icon={<MailInbox48Regular />}>
          {t.mail.emptyFolder}
        </EmptyState>
      </>
    )
  }
  const onCheck = (uid: number, on: boolean) =>
    select((previous) => {
      const next = new Set(previous)
      if (on) {
        next.add(uid)
      } else {
        next.delete(uid)
      }
      return next
    })
  return (
    <>
      <BulkBar
        folder={folder}
        selected={checkedRows}
        busy={bulk.isPending}
        onRun={(change) => run(checkedUids, change)}
        onSelectAll={() => select(() => new Set(all.map((m) => m.uid)))}
        onClear={() => {
          select(() => new Set())
          // The button that had focus goes away with the selection.
          focusMessageList()
        }}
      />
      {status}
      {PURGED_FOLDERS.includes(folder) && <Caption1 className={styles.note}>{t.mail.purgeNote}</Caption1>}
      <MessageList
        checked={checked}
        onCheck={onCheck}
        label={label}
        folder={folder}
        footer={messages.isFetchNextPageError && <ErrorState error={messages.error} onRetry={() => void messages.fetchNextPage()} />}
        messages={all}
        selectedUid={selectedUid}
        hasMore={messages.hasNextPage}
        loadingMore={messages.isFetchingNextPage}
        onOpen={onOpen}
        onLoadMore={() => void messages.fetchNextPage()}
      />
    </>
  )
}
