import { useEffect, useState } from 'react'

const listeners = new Set<() => void>()

function notify(): void {
  listeners.forEach((listener) => listener())
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** A page with unsaved changes holds the reader here until they say otherwise. */
export interface LeaveGuard {
  /** Whether going to this path would lose something; no path means leaving the app. */
  holds(path?: string): boolean
  /** Asks the reader, and calls go once leaving is all right. */
  ask(go: () => void): void
}

let leaveGuard: LeaveGuard | undefined

/** Unset it when the page has nothing to lose. */
export function setLeaveGuard(guard: LeaveGuard | undefined): void {
  leaveGuard = guard
}

/** Does `go`, or asks first when the page has something to lose. For leaving other than by a path: signing out. */
export function askBeforeLeaving(go: () => void, path?: string): void {
  if (leaveGuard?.holds(path)) {
    leaveGuard.ask(go)
  } else {
    go()
  }
}

// Each history entry is numbered, so that a move of the back or forward button
// tells how far it went, and can be taken back while the reader is asked.
function indexOf(state: unknown): number | undefined {
  return typeof state === 'object' && state !== null && 'idx' in state && typeof state.idx === 'number' ? state.idx : undefined
}

let index = indexOf(window.history.state) ?? 0
/** The entry the reader has agreed to leave for. */
let agreed: number | undefined

/** Numbers the current entry, if the browser made it (the first page, a reload of one). */
function numberEntry(): void {
  if (indexOf(window.history.state) !== index) {
    window.history.replaceState({ idx: index }, '')
  }
}

window.addEventListener('popstate', (event) => {
  // An entry with no number is taken as the one before.
  const next = indexOf(event.state) ?? index - 1
  const delta = next - index
  // Our own step back to where the reader was, while they are asked.
  if (delta === 0) {
    return
  }
  if (next !== agreed && leaveGuard?.holds(window.location.pathname)) {
    window.history.go(-delta)
    leaveGuard.ask(() => {
      agreed = next
      // Counted from here: the reader may have moved while being asked.
      window.history.go(next - index)
    })
    return
  }
  agreed = undefined
  index = next
  notify()
})

/**
 * Moves to an in-app path and tells every listener, as the back button does,
 * so the app and the page under it see the same location. Moving to where
 * the reader already is adds no history entry.
 */
export function navigateTo(path: string): void {
  if (path === window.location.pathname + window.location.search) {
    return
  }
  askBeforeLeaving(
    () => {
      numberEntry()
      index += 1
      window.history.pushState({ idx: index }, '', path)
      notify()
    },
    path.split('?')[0],
  )
}

/** Like navigateTo, but replaces the current entry: for a URL the reader cannot use. */
export function replaceWith(path: string): void {
  window.history.replaceState({ idx: index }, '', path)
  notify()
}

/** The current path, kept in step with navigateTo, replaceWith and the back button. */
export function usePathname(): string {
  const [pathname, setPathname] = useState(() => window.location.pathname)
  useEffect(() => subscribe(() => setPathname(window.location.pathname)), [])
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
  useEffect(
    () =>
      subscribe(() =>
        setLocation((old) => {
          const next = currentLocation()
          return old.pathname === next.pathname && old.search === next.search ? old : next
        }),
      ),
    [],
  )
  return location
}
