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
export function formatUsage(usedBytes: number, quotaBytes: number): string {
  return `${formatBytes(usedBytes)} of ${quotaBytes === 0 ? 'unlimited' : formatBytes(quotaBytes)}`
}

/** What a quota field shows for a stored quota, in GiB. */
export function quotaToGib(bytes: number): string {
  return String(Math.round((bytes / GIB) * 100) / 100)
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
