import { Body1, Button, Caption1, SearchBox, Spinner, makeStyles, tokens } from '@fluentui/react-components'
import { useState } from 'react'
import { useSearch } from '../api/queries'
import { ErrorState } from './ErrorState'
import { MessageList } from './MessageList'

const useStyles = makeStyles({
  form: { padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalL}` },
  box: { width: '100%', maxWidth: 'none' },
  note: { display: 'grid', gap: tokens.spacingVerticalS, justifyItems: 'start', padding: tokens.spacingHorizontalL },
  muted: { color: tokens.colorNeutralForeground3 },
  count: { padding: `0 ${tokens.spacingHorizontalL} ${tokens.spacingVerticalXS}`, color: tokens.colorNeutralForeground3 },
})

interface FolderSearchProps {
  readonly folderName: string
  readonly query?: string
  /** An empty query goes back to the folder. */
  readonly onSearch: (query: string) => void
}

/** Searches the folder on Enter; clearing the box goes back to its messages. */
export function FolderSearch({ folderName, query = '', onSearch }: FolderSearchProps) {
  const styles = useStyles()
  const [text, setText] = useState(query)
  // The URL changes the search too (back, a link): the box follows it.
  const [shownQuery, setShownQuery] = useState(query)
  if (query !== shownQuery) {
    setShownQuery(query)
    setText(query)
  }
  return (
    <form
      role="search"
      className={styles.form}
      onSubmit={(event) => {
        event.preventDefault()
        onSearch(text.trim())
      }}
    >
      <SearchBox
        className={styles.box}
        aria-label={`Search ${folderName}`}
        placeholder={`Search ${folderName}`}
        value={text}
        onChange={(_, data) => {
          setText(data.value)
          // The dismiss button, or clearing the box, ends the search at once.
          if (data.value === '' && query !== '') {
            setShownQuery('')
            onSearch('')
          }
        }}
      />
    </form>
  )
}

interface SearchResultsProps {
  readonly folder: string
  readonly folderName: string
  readonly query: string
  readonly selectedUid?: number
  readonly onOpen: (uid: number) => void
}

/**
 * The folder's messages that hold every word, newest first. Each call reads a
 * bounded part of the folder (ADR-009), so a page may hold no match while
 * older mail is still to be searched: the reader goes on with a button.
 */
export function SearchResults({ folder, folderName, query, selectedUid, onOpen }: SearchResultsProps) {
  const styles = useStyles()
  const search = useSearch(folder, query)
  if (search.isPending) {
    return <Spinner className={styles.note} label="Searching" />
  }
  if (!search.data) {
    return <ErrorState error={search.error} onRetry={() => void search.refetch()} />
  }
  const found = search.data.pages.flatMap((page) => page.messages)
  const scanned = search.data.pages.reduce((sum, page) => sum + page.scanned, 0)
  if (found.length === 0) {
    return (
      <div className={styles.note}>
        <Body1 className={styles.muted} role="status">
          {search.hasNextPage ? `No match in the newest ${scanned} messages of ${folderName}.` : `No messages in ${folderName} match “${query}”.`}
        </Body1>
        {search.hasNextPage && (
          <Button disabled={search.isFetchingNextPage} onClick={() => void search.fetchNextPage()}>
            Search older messages
          </Button>
        )}
        {search.isFetchNextPageError && <ErrorState error={search.error} onRetry={() => void search.fetchNextPage()} />}
      </div>
    )
  }
  return (
    <>
      <Caption1 className={styles.count} role="status">
        {found.length === 1 ? '1 message found' : `${found.length} messages found`}
        {search.hasNextPage ? ' so far' : ''}
      </Caption1>
      <MessageList
        label={`Search results in ${folderName}`}
        folder={folder}
        query={query}
        messages={found}
        selectedUid={selectedUid}
        hasMore={search.hasNextPage}
        loadingMore={search.isFetchingNextPage}
        onOpen={onOpen}
        onLoadMore={() => void search.fetchNextPage()}
        footer={search.isFetchNextPageError && <ErrorState error={search.error} onRetry={() => void search.fetchNextPage()} />}
      />
    </>
  )
}
