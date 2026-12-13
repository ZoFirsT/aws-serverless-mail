import { useCallback, useEffect, useState } from 'react'
import { formatRoute, parseRoute, type Route } from './routes'

/** The route lives in the URL, so reload, back and links to a message work. */
export function useRoute(): [Route, (next: Route) => void] {
  const [route, setRoute] = useState(() => parseRoute(window.location.pathname))

  useEffect(() => {
    const onPopState = () => setRoute(parseRoute(window.location.pathname))
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [])

  const navigate = useCallback((next: Route) => {
    window.history.pushState(null, '', formatRoute(next))
    setRoute(next)
  }, [])

  return [route, navigate]
}
