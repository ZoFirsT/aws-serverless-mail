import { useEffect, useState } from 'react'

/**
 * Moves to an in-app path and tells every listener, as the back button does,
 * so the app and the page under it see the same location.
 */
export function navigateTo(path: string): void {
  window.history.pushState(null, '', path)
  window.dispatchEvent(new PopStateEvent('popstate'))
}

/** The current path, kept in step with navigateTo and the back button. */
export function usePathname(): string {
  const [pathname, setPathname] = useState(() => window.location.pathname)
  useEffect(() => {
    const onPopState = () => setPathname(window.location.pathname)
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [])
  return pathname
}
