import { useState } from 'react'

/**
 * A form's values: what the user typed, and until then what is saved. It is
 * unsaved only while the two differ, so typing a change back again clears it.
 */
export function useDraft<T>(saved: T) {
  const [edited, setEdited] = useState<T>()
  const value = edited ?? saved
  return {
    value,
    dirty: edited !== undefined && JSON.stringify(edited) !== JSON.stringify(saved),
    edit: (next: T) => setEdited(next),
    discard: () => setEdited(undefined),
  }
}
