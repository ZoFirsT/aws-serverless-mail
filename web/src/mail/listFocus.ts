/** The id of the open folder's message list, which can take focus. */
export const MESSAGE_LIST_ID = 'message-list'

const DIALOG = '[role="dialog"], [role="alertdialog"]'

/**
 * Puts focus on the message list, as after moving or deleting what had it
 * (#75). It waits a moment, so a closing menu or pane hands focus back first.
 * If a dialog took focus meanwhile, focus stays there: Edit draft closes the
 * message and opens the draft in Compose at once, and taking focus out of the
 * drawer would hide it from screen readers (#114).
 */
export function focusMessageList(): void {
  setTimeout(() => {
    if (document.activeElement?.closest(DIALOG)) {
      return
    }
    document.getElementById(MESSAGE_LIST_ID)?.focus()
  }, 0)
}
