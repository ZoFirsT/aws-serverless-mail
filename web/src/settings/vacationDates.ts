/** The automatic reply's dates (#23): days in the user's time zone, sent as ISO times. */

function localDate(day: string, offset = 0): Date {
  const [year, month, date] = day.split('-').map(Number)
  return new Date(year ?? 0, (month ?? 1) - 1, (date ?? 1) + offset)
}

/** The start of a day (YYYY-MM-DD) in local time. */
export function dayStart(day: string): string {
  return localDate(day).toISOString()
}

/** The end of a last day: the start of the next, so that whole day is in. */
export function dayEnd(day: string): string {
  return localDate(day, 1).toISOString()
}

function dayOf(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

/** The day a start time falls on, for a date field; empty for none. */
export function startDay(iso: string | undefined): string {
  return iso ? dayOf(new Date(iso)) : ''
}

/** The last day before an end time, for a date field; empty for none. */
export function lastDay(iso: string | undefined): string {
  return iso ? dayOf(new Date(new Date(iso).getTime() - 1)) : ''
}
