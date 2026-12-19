import { useLayoutEffect } from 'react'

/**
 * Rendered inside a dialog's surface: gives focus back to the element that had
 * it when the dialog opened, once the dialog is gone. Fluent does that only for
 * a dialog opened by its DialogTrigger; ours open from state, so focus was left
 * on the page body. Keyboard users lost their place, and a drawer behind the
 * dialog stopped being the active modal, which hid it from screen readers (#114).
 */
export function ReturnFocus(): null {
  // A layout effect runs before Fluent's own effect moves focus into the dialog,
  // and its cleanup after the dialog's focus trap has let go.
  useLayoutEffect(() => {
    const active = document.activeElement
    const returnTo = active instanceof HTMLElement && active !== document.body ? active : null
    return () => {
      // Gone with what the dialog confirmed (a closed drawer, a deleted row): nothing to return to.
      if (returnTo?.isConnected) {
        returnTo.focus()
      }
    }
  }, [])
  return null
}
