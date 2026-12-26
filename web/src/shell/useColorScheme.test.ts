import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { neutral, night } from '../design/tokens'
import { COLOR_SCHEME_KEY, useColorScheme } from './useColorScheme'

/** A matchMedia whose dark-mode answer the test changes. */
function fakeSystem(dark: boolean) {
  const listeners = new Set<() => void>()
  const query = {
    get matches() {
      return dark
    },
    addEventListener: (_: string, listener: () => void) => listeners.add(listener),
    removeEventListener: (_: string, listener: () => void) => listeners.delete(listener),
  }
  vi.stubGlobal('matchMedia', vi.fn(() => query))
  return {
    set(next: boolean) {
      dark = next
      listeners.forEach((listener) => listener())
    },
  }
}

describe('useColorScheme', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    document.documentElement.style.colorScheme = ''
  })

  it('follows the system until the user chooses, and as it changes', () => {
    const system = fakeSystem(false)
    const { result } = renderHook(() => useColorScheme())
    expect(result.current).toMatchObject({ preference: 'system', dark: false })

    act(() => system.set(true))

    expect(result.current.dark).toBe(true)
    expect(document.documentElement.style.colorScheme).toBe('dark')
  })

  it('gives the browser\'s own bar the color of the top bar', () => {
    fakeSystem(false)
    const meta = document.head.appendChild(Object.assign(document.createElement('meta'), { name: 'theme-color' }))
    const { result } = renderHook(() => useColorScheme())
    expect(meta.content).toBe(neutral[0])

    act(() => result.current.setPreference('dark'))

    expect(meta.content).toBe(night.surface)
    meta.remove()
  })

  it('keeps the choice in the browser', () => {
    fakeSystem(false)
    const { result } = renderHook(() => useColorScheme())

    act(() => result.current.setPreference('dark'))

    expect(result.current).toMatchObject({ preference: 'dark', dark: true })
    expect(localStorage.getItem(COLOR_SCHEME_KEY)).toBe('dark')
    expect(renderHook(() => useColorScheme()).result.current.preference).toBe('dark')
  })

  it('ignores a stored value it does not know, and a browser without matchMedia', () => {
    localStorage.setItem(COLOR_SCHEME_KEY, 'purple')
    vi.stubGlobal('matchMedia', undefined)

    const { result } = renderHook(() => useColorScheme())

    expect(result.current).toMatchObject({ preference: 'system', dark: false })
  })
})
