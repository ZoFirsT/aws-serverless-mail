import { createContext, useContext, useEffect, useId } from 'react'

/** The settings page hears which of its forms hold changes, by an id of their own. */
export type ReportUnsaved = (id: string, unsaved: boolean) => void

export const UnsavedContext = createContext<ReportUnsaved | undefined>(undefined)

/** Tells the page while this form holds changes, and stops telling once it is gone. */
export function useUnsaved(unsaved: boolean): void {
  const report = useContext(UnsavedContext)
  const id = useId()
  useEffect(() => {
    report?.(id, unsaved)
    return () => report?.(id, false)
  }, [report, id, unsaved])
}
