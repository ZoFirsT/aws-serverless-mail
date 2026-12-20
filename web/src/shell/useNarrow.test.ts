import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { fakeScreen } from '../test/fakes'
import { useNarrow } from './useNarrow'

afterEach(() => vi.unstubAllGlobals())

describe('useNarrow', () => {
  it('follows the window as it crosses the limit', () => {
    const resize = fakeScreen({ narrow: false })
    const { result } = renderHook(() => useNarrow())
    expect(result.current).toBe(false)

    act(() => resize({ narrow: true }))

    expect(result.current).toBe(true)
  })

  it('takes a browser without media queries for a wide one', () => {
    vi.stubGlobal('matchMedia', undefined)

    expect(renderHook(() => useNarrow()).result.current).toBe(false)
  })
})
