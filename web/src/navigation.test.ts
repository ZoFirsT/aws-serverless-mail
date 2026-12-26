import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { navigateTo, replaceWith, setLeaveGuard, useLocation, usePathname } from './navigation'

describe('navigation', () => {
  afterEach(() => {
    setLeaveGuard(undefined)
    window.history.replaceState(null, '', '/')
    vi.restoreAllMocks()
  })

  it('moves to a path and keeps every listener in step', () => {
    window.history.replaceState(null, '', '/mail/inbox')
    const { result } = renderHook(() => usePathname())
    const length = window.history.length

    act(() => navigateTo('/admin'))

    expect(window.location.pathname).toBe('/admin')
    expect(result.current).toBe('/admin')
    expect(window.history.length).toBe(length + 1)
  })

  it('adds no history entry for the page the reader is on', () => {
    window.history.replaceState(null, '', '/admin')
    const push = vi.spyOn(window.history, 'pushState')

    navigateTo('/admin')

    expect(push).not.toHaveBeenCalled()
  })

  it('replaces the current entry for a URL the reader cannot use', () => {
    window.history.replaceState(null, '', '/admin')
    const { result } = renderHook(() => usePathname())
    const length = window.history.length

    act(() => replaceWith('/mail/inbox'))

    expect(result.current).toBe('/mail/inbox')
    expect(window.history.length).toBe(length)
  })

  it('follows the back button', () => {
    const { result } = renderHook(() => usePathname())

    act(() => {
      window.history.replaceState(null, '', '/mail/junk')
      window.dispatchEvent(new PopStateEvent('popstate'))
    })

    expect(result.current).toBe('/mail/junk')
  })

  it('keeps the search part of the location, and moves when only it changes', () => {
    window.history.replaceState(null, '', '/mail/inbox')
    const { result } = renderHook(() => useLocation())

    act(() => navigateTo('/mail/inbox?q=report'))

    expect(result.current).toEqual({ pathname: '/mail/inbox', search: '?q=report' })
    expect(window.location.search).toBe('?q=report')
  })

  it('lets a guard hold a move until it says go', () => {
    window.history.replaceState(null, '', '/settings')
    const held: (() => void)[] = []
    setLeaveGuard((go) => held.push(go))

    navigateTo('/mail/inbox')
    expect(window.location.pathname).toBe('/settings')

    held[0]?.()
    expect(window.location.pathname).toBe('/mail/inbox')
  })
})
