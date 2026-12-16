import { useEffect, useRef } from 'react'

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

/** Keys typed into a field, or into the editor, are text. */
function isTyping(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName))
}

/** A dialog or drawer has the keys: Escape and its own fields. */
function dialogOpen(): boolean {
  return document.querySelector('[role="dialog"], [role="alertdialog"]') !== null
}

/**
 * The mail page's keyboard shortcuts (#23), as most webmail has them: / to
 * search, c to write, g then i, s or d to go to a folder, ? to list them.
 * None fires while the user types, holds Ctrl, Alt or Cmd, or works in a dialog.
 */
export function useShortcuts(actions: ShortcutActions): void {
  const latest = useRef(actions)
  useEffect(() => {
    latest.current = actions
  })

  useEffect(() => {
    let awaitingFolder = 0
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || isTyping(event.target) || dialogOpen()) {
        return
      }
      const now = Date.now()
      if (awaitingFolder && now - awaitingFolder < SEQUENCE_MS) {
        awaitingFolder = 0
        const folder = FOLDER_KEYS[event.key]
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
      }[event.key]
      if (act) {
        event.preventDefault()
        act()
      }
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [])
}
