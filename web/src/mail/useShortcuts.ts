import { useEffect, useRef } from 'react'
import { shortcutKey } from './shortcutKey'

export interface ShortcutActions {
  readonly search: () => void
  readonly compose: () => void
  readonly goTo: (folder: string) => void
  readonly help: () => void
}

/** g, then one of these, opens the folder. */
export const FOLDER_KEYS: Readonly<Record<string, string>> = { i: 'inbox', s: 'sent', d: 'drafts' }
/** How long g waits for its folder key. */
const SEQUENCE_MS = 1500

/** Inputs that take no text: a key pressed there is not typing. */
const TEXTLESS_INPUTS: readonly string[] = ['checkbox', 'radio', 'button']

/** Keys typed into a field or the editor are text; in a menu, list or grid they are its own. */
function isTyping(target: EventTarget | null): boolean {
  if (target instanceof HTMLInputElement && TEXTLESS_INPUTS.includes(target.type)) {
    return false
  }
  return (
    target instanceof HTMLElement &&
    (target.isContentEditable ||
      ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName) ||
      target.closest('[role^="menu"], [role="listbox"], [role="combobox"], [role="tree"], [role="grid"]') !== null)
  )
}

/** A dialog, drawer or open menu has the keys: Escape, typeahead and its own fields. */
function somethingOpen(): boolean {
  return document.querySelector('[role="dialog"], [role="alertdialog"], [role="menu"]') !== null
}

/**
 * The mail page's keyboard shortcuts (#23), as most webmail has them: / to
 * search, c to write, g then i, s or d to go to a folder, ? to list them.
 * MessageList takes x itself, as it acts on the row in focus.
 * None fires while the user types, holds Ctrl, Alt or Cmd, or works in a dialog.
 */
export function useShortcuts(actions: ShortcutActions, enabled = true): void {
  const latest = useRef(actions)
  const on = useRef(enabled)
  useEffect(() => {
    latest.current = actions
    on.current = enabled
  })

  useEffect(() => {
    let awaitingFolder = 0
    const onKeyDown = (event: KeyboardEvent) => {
      // Caps Lock still works; Shift does not, but for ?, which needs it.
      const key = shortcutKey(event)
      if (
        !on.current ||
        event.defaultPrevented ||
        event.repeat ||
        event.isComposing ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey ||
        (event.shiftKey && key !== '?') ||
        isTyping(event.target) ||
        somethingOpen()
      ) {
        return
      }
      const now = Date.now()
      if (awaitingFolder && now - awaitingFolder < SEQUENCE_MS) {
        awaitingFolder = 0
        const folder = FOLDER_KEYS[key]
        if (folder) {
          event.preventDefault()
          latest.current.goTo(folder)
        }
        return
      }
      awaitingFolder = 0
      const act = {
        '/': () => latest.current.search(),
        c: () => latest.current.compose(),
        '?': () => latest.current.help(),
        g: () => {
          awaitingFolder = now
        },
      }[key]
      if (act) {
        event.preventDefault()
        act()
      }
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [])
}
