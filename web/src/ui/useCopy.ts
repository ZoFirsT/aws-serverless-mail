import { useEffect, useState } from 'react'

const COPIED_MS = 2000

interface Copy {
  /** The key copied last, for two seconds. */
  readonly copied: string | undefined
  readonly copyFailed: boolean
  readonly copy: (key: string, text: string) => Promise<void>
}

/** Copies text and remembers for a moment which of a component's copy buttons did it. */
export function useCopy(): Copy {
  const [copied, setCopied] = useState<string | undefined>()
  const [copyFailed, setCopyFailed] = useState(false)

  useEffect(() => {
    if (copied === undefined) {
      return undefined
    }
    const timer = setTimeout(() => setCopied(undefined), COPIED_MS)
    return () => clearTimeout(timer)
  }, [copied])

  async function copy(key: string, text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text)
      setCopyFailed(false)
      setCopied(key)
    } catch {
      setCopyFailed(true)
    }
  }

  return { copied, copyFailed, copy }
}
