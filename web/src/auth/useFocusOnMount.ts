import { useEffect, useRef } from 'react'

/**
 * A form that replaces another one gets the focus on its first field, since
 * the button that had it is gone. The first form of the page leaves it alone.
 */
export function useFocusOnMount(replacesAnother = true) {
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (replacesAnother) {
      input.current?.focus()
    }
  }, [replacesAnother])
  return input
}
