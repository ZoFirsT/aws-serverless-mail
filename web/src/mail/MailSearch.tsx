import { Body1, Button, Caption1, SearchBox, Spinner, makeStyles, tokens } from '@fluentui/react-components'
import { useState } from 'react'
import { useSearch } from '../api/queries'
import { ErrorState } from './ErrorState'
import { newestFirst } from './listOrder'
import { MessageList } from './MessageList'
import { useI18n } from '../i18n/useI18n'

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
  const { t } = useI18n()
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
        aria-label={t.search.searchIn(folderName)}
        placeholder={t.search.searchIn(folderName)}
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
  const { t } = useI18n()
  if (search.isPending) {
    return <Spinner className={styles.note} label={t.search.searching} />
  }
  if (!search.data) {
    return <ErrorState error={search.error} onRetry={() => void search.refetch()} />
  }
  const found = newestFirst(search.data.pages.flatMap((page) => page.messages))
  const scanned = search.data.pages.reduce((sum, page) => sum + page.scanned, 0)
  if (found.length === 0) {
    return (
      <div className={styles.note}>
        <Body1 className={styles.muted} role="status">
          {search.hasNextPage ? t.search.noneSoFar(scanned, folderName) : t.search.none(folderName, query)}
        </Body1>
        {search.hasNextPage && (
          <Button disabled={search.isFetchingNextPage} onClick={() => void search.fetchNextPage()}>
            {t.search.older}
          </Button>
        )}
        {search.isFetchNextPageError && <ErrorState error={search.error} onRetry={() => void search.fetchNextPage()} />}
      </div>
    )
  }
  return (
    <>
      <Caption1 className={styles.count} role="status">
        {t.search.found(found.length, search.hasNextPage)}
      </Caption1>
      <MessageList
        label={t.search.results(folderName)}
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
