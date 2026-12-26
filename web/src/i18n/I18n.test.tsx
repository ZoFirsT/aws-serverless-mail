import { act, render, renderHook, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { DeliveryStatus } from '../mail/DeliveryStatus'
import { formatFullDate } from '../mail/format'
import { I18nProvider } from './I18n'
import { en, th } from './messages'
import { folderLabel, LANGUAGE_KEY, useI18n } from './useI18n'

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

  it('names the product the same in every language', () => {
    expect(en.shell.product).toBe('Paravion')
    expect(th.shell.product).toBe('Paravion')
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

  it('switches back to English, and the page says so', () => {
    localStorage.setItem(LANGUAGE_KEY, 'th')
    const { result } = renderHook(() => useI18n(), { wrapper })
    expect(document.documentElement.lang).toBe('th')

    act(() => result.current.setLang('en'))

    expect(document.documentElement.lang).toBe('en')
    expect(result.current.t.mail.newMessage).toBe('New message')
  })

  it('shows a delivery state in Thai', () => {
    localStorage.setItem(LANGUAGE_KEY, 'th')

    render(
      <I18nProvider>
        <DeliveryStatus delivery={{ 'carol@example.org': { status: 'delivered', at: '2026-12-16T09:00:00Z' } }} />
      </I18nProvider>,
    )

    expect(screen.getByText('การส่ง')).toBeInTheDocument()
    expect(screen.getByText(/ส่งถึงแล้ว/)).toBeInTheDocument()
  })
})

describe('folderLabel', () => {
  it('names system folders in the language, and keeps the names of the rest', () => {
    expect(folderLabel(th, { name: 'Inbox', role: 'inbox' })).toBe('กล่องจดหมายเข้า')
    expect(folderLabel(en, { name: 'Archive', role: 'archive' })).toBe('Archive')
    expect(folderLabel(th, { name: 'Work' })).toBe('Work')
    expect(folderLabel(th, { name: 'Spam box', role: 'spam' })).toBe('Spam box')
    expect(folderLabel(th, { name: 'x', role: 'loading' })).toBe('x')
  })
})

describe('dates in Thai', () => {
  it('count years in the Buddhist era', () => {
    expect(formatFullDate('2026-12-16T09:00:00Z', 'th-TH')).toContain('2569')
  })
})

