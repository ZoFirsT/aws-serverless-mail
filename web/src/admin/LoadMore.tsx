import { Button } from '@fluentui/react-components'
import { useI18n } from '../i18n/useI18n'

interface LoadMoreProps {
  readonly hasMore: boolean
  readonly isLoading: boolean
  readonly onLoad: () => void
}

/** The next page of a paged list, on request. */
export function LoadMore({ hasMore, isLoading, onLoad }: LoadMoreProps) {
  const { t } = useI18n()
  if (!hasMore) {
    return null
  }
  return (
    <Button onClick={onLoad} disabled={isLoading}>
      {isLoading ? t.app.loading : t.admin.loadMore}
    </Button>
  )
}
