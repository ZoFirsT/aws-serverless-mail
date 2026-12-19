import { describe, expect, it } from 'vitest'
import { shortcutKey } from './shortcutKey'

const press = (key: string, code: string, shiftKey = false) => shortcutKey({ key, code, shiftKey })

describe('shortcutKey', () => {
  it('is the letter typed, whatever the Caps Lock', () => {
    expect(press('x', 'KeyX')).toBe('x')
    expect(press('X', 'KeyX')).toBe('x')
    expect(press('Escape', 'Escape')).toBe('Escape')
  })

  it('follows a Latin layout, not the place of the key', () => {
    expect(press('c', 'KeyI')).toBe('c') // Dvorak
    expect(press('?', 'Minus', true)).toBe('?') // German
  })

  it('is the Latin key in that place on a layout that types another script', () => {
    expect(press('ป', 'KeyX')).toBe('x')
    expect(press('ฝ', 'Slash')).toBe('/')
    expect(press('ฦ', 'Slash', true)).toBe('?')
    expect(press('ๅ', 'Digit1')).toBe('ๅ')
  })
})
