export interface Address {
  readonly name?: string
  readonly email: string
}

const SEEN_FLAG = '\\Seen'
const KIB = 1024
const MIB = KIB * KIB

export function formatAddresses(addresses: readonly Address[], unknown = '(unknown sender)'): string {
  if (addresses.length === 0) {
    return unknown
  }
  return addresses.map((a) => a.name || a.email).join(', ')
}

/** Like most mail apps: the time for today, the day this year, the date before. */
export function formatListDate(iso: string, now: Date = new Date(), locale?: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) {
    return ''
  }
  if (date.toDateString() === now.toDateString()) {
    return date.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit', hour12: false })
  }
  if (date.getFullYear() === now.getFullYear()) {
    return date.toLocaleDateString(locale, { day: 'numeric', month: 'short' })
  }
  return date.toLocaleDateString(locale, { day: '2-digit', month: '2-digit', year: 'numeric' })
}

export function formatFullDate(iso: string, locale?: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleString(locale, { dateStyle: 'full', timeStyle: 'short' })
}

export function formatSize(bytes: number): string {
  if (bytes < KIB) {
    return `${bytes} B`
  }
  if (bytes < MIB) {
    return `${Math.round(bytes / KIB)} KB`
  }
  return `${(bytes / MIB).toFixed(1)} MB`
}

export function isUnread(flags: readonly string[]): boolean {
  return !flags.includes(SEEN_FLAG)
}

/** The IMAP flag of a flagged message. */
export const FLAGGED = '\\Flagged'

export function isFlagged(flags: readonly string[]): boolean {
  return flags.includes(FLAGGED)
}
