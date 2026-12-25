import { useLayoutEffect, useRef } from 'react'

const DIALOG = '[role="dialog"], [role="alertdialog"]'

/**
 * Rendered inside a dialog's surface: gives focus back to the element that had
 * it when the dialog opened, once the dialog is gone. Fluent does that only for
 * a dialog opened by its DialogTrigger; ours open from state, so focus was left
 * on the page body. Keyboard users lost their place, and a drawer behind the
 * dialog stopped being the active modal, which hid it from screen readers (#114).
 * When that element is gone, focus goes to the element with fallbackId, if any;
 * several IDs, separated by spaces, are tried in order.
 */
export function ReturnFocus({ fallbackId }: { readonly fallbackId?: string } = {}): null {
  const mounted = useRef(false)
  // The first one found is kept: when the effect runs again, focus is in the dialog already.
  const returnTo = useRef<HTMLElement | null>(null)
  // A layout effect runs before Fluent's own effect moves focus into the dialog
  // (children's effects run before their parents', so this stays a child of the surface).
  useLayoutEffect(() => {
    mounted.current = true
    const active = document.activeElement
    returnTo.current ??= active instanceof HTMLElement && active !== document.body ? active : null
    return () => {
      mounted.current = false
      // After the commit: React puts back the element that had focus before it,
      // which undoes a focus() made while the dialog is being removed.
      queueMicrotask(() => {
        // Mounted again: StrictMode's trial unmount in development, the dialog is still open.
        if (mounted.current) {
          return
        }
        // Another dialog opened in this one's place and has the focus: it stays there.
        if (document.activeElement?.closest(DIALOG)) {
          return
        }
        if (returnTo.current?.isConnected) {
          returnTo.current.focus()
          // A button is disabled while what was confirmed runs, and cannot take focus.
          // Its dialog can: without focus in it, the dialog is hidden from screen readers.
          if (document.activeElement !== returnTo.current) {
            returnTo.current.closest<HTMLElement>(DIALOG)?.focus()
          }
          return
        }
        // Gone with what the dialog confirmed (a closed drawer, a deleted row),
        // or with the menu that opened it.
        const fallbacks = fallbackId?.split(' ').map((id) => document.getElementById(id))
        fallbacks?.find((element) => element !== null)?.focus()
      })
    }
  }, [fallbackId])
  return null
}
