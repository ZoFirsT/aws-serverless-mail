import { Button } from '@fluentui/react-components'

interface LoadMoreProps {
  readonly hasMore: boolean
  readonly isLoading: boolean
  readonly onLoad: () => void
}

/** The next page of a paged list, on request. */
export function LoadMore({ hasMore, isLoading, onLoad }: LoadMoreProps) {
  if (!hasMore) {
    return null
  }
  return (
    <Button onClick={onLoad} disabled={isLoading}>
      {isLoading ? 'Loading' : 'Load more'}
    </Button>
  )
}
