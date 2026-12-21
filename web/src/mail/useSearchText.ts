import { useState } from 'react'

interface SearchText {
  readonly folder: string
  readonly query: string
  readonly text: string
}

/**
 * What is typed in a folder's search box. It is kept above the box, which
 * moves between the top bar and the list when the window changes, so the
 * words survive the move. A new folder, or a search from the URL (back, a
 * link), starts it again from that search.
 */
export function useSearchText(folder: string, query: string): readonly [string, (text: string) => void] {
  const [state, setState] = useState<SearchText>({ folder, query, text: query })
  const current = state.folder === folder && state.query === query ? state : { folder, query, text: query }
  if (current !== state) {
    setState(current)
  }
  return [current.text, (text) => setState({ ...current, text })]
}
