import { useEffect, useState } from 'react'

function notify(): void {
  window.dispatchEvent(new PopStateEvent('popstate'))
}

/** Asked before the app moves on; it calls `go` once leaving is all right. */
export type LeaveGuard = (go: () => void) => void

let leaveGuard: LeaveGuard | undefined

/** A page with unsaved changes holds the reader here until they say otherwise; unset it when it has none. */
export function setLeaveGuard(guard: LeaveGuard | undefined): void {
  leaveGuard = guard
}

/**
 * Moves to an in-app path and tells every listener, as the back button does,
 * so the app and the page under it see the same location. Moving to where
 * the reader already is adds no history entry.
 */
export function navigateTo(path: string): void {
  if (path === window.location.pathname + window.location.search) {
    return
  }
  const go = () => {
    window.history.pushState(null, '', path)
    notify()
  }
  if (leaveGuard) {
    leaveGuard(go)
  } else {
    go()
  }
}

/** Like navigateTo, but replaces the current entry: for a URL the reader cannot use. */
export function replaceWith(path: string): void {
  window.history.replaceState(null, '', path)
  notify()
}

/** The current path, kept in step with navigateTo, replaceWith and the back button. */
export function usePathname(): string {
  const [pathname, setPathname] = useState(() => window.location.pathname)
  useEffect(() => {
    const onPopState = () => setPathname(window.location.pathname)
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [])
  return pathname
}

export interface Location {
  readonly pathname: string
  readonly search: string
}

function currentLocation(): Location {
  return { pathname: window.location.pathname, search: window.location.search }
}

/** The current path and search (?q=), kept in step as usePathname is. */
export function useLocation(): Location {
  const [location, setLocation] = useState(currentLocation)
  useEffect(() => {
    const onPopState = () =>
      setLocation((old) => {
        const next = currentLocation()
        return old.pathname === next.pathname && old.search === next.search ? old : next
      })
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [])
  return location
}
