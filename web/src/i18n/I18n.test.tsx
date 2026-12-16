import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { I18nProvider } from './I18n'
import { LANGUAGE_KEY, useI18n } from './useI18n'

const wrapper = ({ children }: { children: ReactNode }) => <I18nProvider>{children}</I18nProvider>

describe('I18nProvider', () => {
  afterEach(() => {
    localStorage.clear()
    vi.unstubAllGlobals()
  })

  it("starts in the browser's language, Thai or else English", () => {
    vi.stubGlobal('navigator', { ...navigator, languages: ['th-TH', 'en'], language: 'th-TH' })

    const { result } = renderHook(() => useI18n(), { wrapper })

    expect(result.current.lang).toBe('th')
    expect(result.current.locale).toBe('th-TH')
    expect(result.current.t.mail.newMessage).toBe('เขียนเมล')
    expect(document.documentElement.lang).toBe('th')
  })

  it('keeps the chosen language in the browser', () => {
    const { result } = renderHook(() => useI18n(), { wrapper })
    expect(result.current.lang).toBe('en')

    act(() => result.current.setLang('th'))

    expect(localStorage.getItem(LANGUAGE_KEY)).toBe('th')
    expect(renderHook(() => useI18n(), { wrapper }).result.current.lang).toBe('th')
  })

  it('speaks English outside a provider, and ignores a stored language it does not know', () => {
    localStorage.setItem(LANGUAGE_KEY, 'fr')

    expect(renderHook(() => useI18n()).result.current.lang).toBe('en')
    expect(renderHook(() => useI18n(), { wrapper }).result.current.lang).toBe('en')
  })
})
