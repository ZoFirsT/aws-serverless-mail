import { useMemo } from 'react'
import { navigateTo, usePathname } from './navigation'
import { formatRoute, parseRoute, type Route } from './routes'

function navigate(next: Route): void {
  navigateTo(formatRoute(next))
}

/** The route lives in the URL, so reload, back and links to a message work. */
export function useRoute(): [Route, (next: Route) => void] {
  const pathname = usePathname()
  const route = useMemo(() => parseRoute(pathname), [pathname])
  return [route, navigate]
}
