import { en, type Messages } from '../i18n/messages'

const GIB = 1024 ** 3
const MIB = 1024 ** 2
const KIB = 1024

function trim(value: number): string {
  return Number.isInteger(value) ? String(value) : value.toFixed(1)
}

/** Storage in the largest unit that reads well: 5 GiB, 1.5 GiB, 300 MiB. */
export function formatBytes(bytes: number): string {
  if (bytes >= GIB) {
    return `${trim(Math.round((bytes / GIB) * 10) / 10)} GiB`
  }
  if (bytes >= MIB) {
    return `${trim(Math.round((bytes / MIB) * 10) / 10)} MiB`
  }
  if (bytes >= KIB) {
    return `${Math.round(bytes / KIB)} KiB`
  }
  return `${bytes} B`
}

/** A quota of 0 means no limit. */
export function formatUsage(usedBytes: number, quotaBytes: number, words: Messages['admin'] = en.admin): string {
  const used = formatBytes(usedBytes)
  return quotaBytes === 0 ? words.users.usageUnlimited(used) : words.users.usage(used, formatBytes(quotaBytes))
}

/** What a quota field shows for a stored quota, in GiB. */
export function quotaToGib(bytes: number): string {
  const rounded = Math.round((bytes / GIB) * 100) / 100
  // A small quota must not read as 0, which means no limit.
  return rounded === 0 && bytes > 0 ? String(bytes / GIB) : String(rounded)
}

/** Whether a typed quota means the stored one: as shown, or as the same number of bytes. */
export function sameQuota(input: string, bytes: number): boolean {
  return input.trim() === quotaToGib(bytes) || gibToQuota(input) === bytes
}

const MAX_QUOTA_GIB = 1024 * 1024

/** A quota typed in GiB (0 = unlimited), or undefined when it is not a usable number. */
export function gibToQuota(input: string): number | undefined {
  const text = input.trim()
  if (!/^\d+(\.\d+)?$/.test(text)) {
    return undefined
  }
  const gib = Number(text)
  return gib <= MAX_QUOTA_GIB ? Math.round(gib * GIB) : undefined
}

export function formatAuditTime(iso: string, locale?: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? iso : date.toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' })
}

/** Control and invisible formatting characters (bidi overrides, zero-width) that could disguise text. */
const HIDDEN = /[\p{Cc}\p{Cf}]/gu

/** Text another admin wrote, as it may safely be shown: hidden characters become a visible mark. */
export function plainText(text: string): string {
  return text.replace(HIDDEN, '\uFFFD')
}
