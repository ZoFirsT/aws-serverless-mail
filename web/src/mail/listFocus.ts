/** The id of the open folder's message list, which can take focus. */
export const MESSAGE_LIST_ID = 'message-list'

/**
 * Puts focus on the message list, as after moving or deleting what had it
 * (#75). It waits a moment, so a closing menu or pane hands focus back first.
 */
export function focusMessageList(): void {
  setTimeout(() => document.getElementById(MESSAGE_LIST_ID)?.focus(), 0)
}
