const ASCII = /^[ -~]$/
const LETTER_CODE = /^Key([A-Z])$/

/**
 * The key a shortcut goes by: the letter typed, in lower case. A layout of
 * another script, such as Thai, types no Latin letter at all; there it is the
 * one in that place on a US keyboard, which is what such keyboards also print.
 */
export function shortcutKey({ key, code, shiftKey }: Pick<KeyboardEvent, 'key' | 'code' | 'shiftKey'>): string {
  if (key.length !== 1) {
    return key
  }
  if (ASCII.test(key)) {
    return key.toLowerCase()
  }
  if (code === 'Slash') {
    return shiftKey ? '?' : '/'
  }
  return LETTER_CODE.exec(code)?.[1]?.toLowerCase() ?? key
}
