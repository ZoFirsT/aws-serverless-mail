import { useState } from 'react'
import { ApiError } from '../api/client'
import { useDeleteUser } from './directoryQueries'
import type { DirectoryUser } from './types'

export interface MailboxDeletion {
  /** The mailbox the dialog asks about. */
  readonly user: DirectoryUser | undefined
  /** The address of the mailbox that was just deleted. */
  readonly deleted: string | undefined
  readonly isPending: boolean
  readonly error: unknown
  readonly ask: (user: DirectoryUser) => void
  readonly cancel: () => void
  readonly run: () => void
  readonly dismiss: () => void
}

/**
 * One mailbox deletion, from the question to the notice that it is done. The tab
 * keeps it, not the dialog: the row is gone once the list is read again, and the
 * notice must outlive both.
 */
export function useMailboxDeletion(domain: string): MailboxDeletion {
  const remove = useDeleteUser(domain)
  // The user itself, not its ID: the list may lose the row while the dialog is open.
  const [user, setUser] = useState<DirectoryUser | undefined>()
  const [deleted, setDeleted] = useState<string | undefined>()

  function run(): void {
    if (!user) {
      return
    }
    const done = () => {
      setUser(undefined)
      setDeleted(user.email)
    }
    remove.mutate(user, {
      onSuccess: done,
      // An earlier try deleted it, and its answer never arrived.
      onError: (error) => error instanceof ApiError && error.code === 'mailbox_gone' && done(),
    })
  }

  return {
    user,
    deleted,
    isPending: remove.isPending,
    error: remove.error,
    ask: (asked) => {
      remove.reset()
      setDeleted(undefined)
      setUser(asked)
    },
    cancel: () => setUser(undefined),
    run,
    dismiss: () => setDeleted(undefined),
  }
}
