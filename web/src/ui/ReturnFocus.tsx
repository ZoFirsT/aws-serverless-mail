import { useLayoutEffect, useRef } from 'react'

/**
 * Rendered inside a dialog's surface: gives focus back to the element that had
 * it when the dialog opened, once the dialog is gone. Fluent does that only for
 * a dialog opened by its DialogTrigger; ours open from state, so focus was left
 * on the page body. Keyboard users lost their place, and a drawer behind the
 * dialog stopped being the active modal, which hid it from screen readers (#114).
 * When that element is gone, focus goes to the element with fallbackId, if any.
 */
export function ReturnFocus({ fallbackId }: { readonly fallbackId?: string } = {}): null {
  const mounted = useRef(false)
  // A layout effect runs before Fluent's own effect moves focus into the dialog
  // (children's effects run before their parents', so this stays a child of the surface).
  useLayoutEffect(() => {
    mounted.current = true
    const active = document.activeElement
    const returnTo = active instanceof HTMLElement && active !== document.body ? active : null
    return () => {
      mounted.current = false
      // After the commit: React puts back the element that had focus before it,
      // which undoes a focus() made while the dialog is being removed.
      queueMicrotask(() => {
        // Mounted again: StrictMode's trial unmount in development, the dialog is still open.
        if (mounted.current) {
          return
        }
        if (returnTo?.isConnected) {
          returnTo.focus()
          return
        }
        // Gone with what the dialog confirmed (a closed drawer, a deleted row),
        // or with the menu that opened it.
        if (fallbackId) {
          document.getElementById(fallbackId)?.focus()
        }
      })
    }
  }, [fallbackId])
  return null
}
