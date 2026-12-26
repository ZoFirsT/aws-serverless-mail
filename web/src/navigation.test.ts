import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { askBeforeLeaving, navigateTo, replaceWith, setLeaveGuard, useLocation, usePathname } from './navigation'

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
    setLeaveGuard({ holds: () => true, ask: (go) => held.push(go) })

    navigateTo('/mail/inbox')
    expect(window.location.pathname).toBe('/settings')

    held[0]?.()
    expect(window.location.pathname).toBe('/mail/inbox')
  })

  it('holds the back button until the guard says go', async () => {
    window.history.replaceState(null, '', '/mail/inbox')
    const { result } = renderHook(() => usePathname())
    act(() => navigateTo('/settings'))
    const held: (() => void)[] = []
    setLeaveGuard({ holds: () => true, ask: (go) => held.push(go) })

    window.history.back()
    await waitFor(() => expect(held).toHaveLength(1))
    await waitFor(() => expect(window.location.pathname).toBe('/settings'))
    expect(result.current).toBe('/settings')

    act(() => held[0]?.())
    await waitFor(() => expect(result.current).toBe('/mail/inbox'))
    expect(window.location.pathname).toBe('/mail/inbox')
  })

  it('leaves for the agreed entry although the reader moved while being asked', async () => {
    const moved = () => new Promise((resolve) => window.addEventListener('popstate', resolve, { once: true }))
    window.history.replaceState(null, '', '/mail/inbox')
    navigateTo('/settings/identity')
    navigateTo('/settings')
    replaceWith('/settings/identity')
    const held: (() => void)[] = []
    setLeaveGuard({ holds: (path) => path !== '/settings/identity', ask: (go) => held.push(go) })

    window.history.go(-2)
    await waitFor(() => expect(held).toHaveLength(1))
    await waitFor(() => expect(window.location.pathname).toBe('/settings/identity'))
    // With the question open, one step back within the same section.
    const step = moved()
    window.history.back()
    await step

    held[0]?.()
    await waitFor(() => expect(window.location.pathname).toBe('/mail/inbox'))

    // The agreement was spent: the next way out asks again.
    const forward = moved()
    window.history.forward()
    await forward
    window.history.back()
    await waitFor(() => expect(held).toHaveLength(2))
  })

  it('moves without asking where the guard has nothing to lose', () => {
    window.history.replaceState(null, '', '/settings')
    const ask = vi.fn()
    setLeaveGuard({ holds: (path) => path === undefined, ask })

    navigateTo('/settings/identity?x=1')
    expect(window.location.pathname).toBe('/settings/identity')
    expect(ask).not.toHaveBeenCalled()

    const go = vi.fn()
    askBeforeLeaving(go)
    expect(ask).toHaveBeenCalledWith(go)
    expect(go).not.toHaveBeenCalled()
  })
})
