import { useMemo } from 'react'
import { navigateTo, useLocation } from './navigation'
import { formatRoute, parseRoute, type Route } from './routes'

function navigate(next: Route): void {
  navigateTo(formatRoute(next))
}

/** The route lives in the URL, so reload, back and links to a message work. */
export function useRoute(): [Route, (next: Route) => void] {
  const { pathname, search } = useLocation()
  const route = useMemo(() => parseRoute(pathname, search), [pathname, search])
  return [route, navigate]
}
