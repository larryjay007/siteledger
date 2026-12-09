const dateFormat = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })

/** "2026-12-08T09:00:00Z" becomes "8 Dec 2026". An unreadable date becomes an empty string. */
export function formatDate(iso: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? '' : dateFormat.format(date)
}

/** 2726 becomes "2.7 KB"; 5242880 becomes "5.0 MB". */
export function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/** "2026-12-08" becomes "8 Dec 2026", read as a calendar day so no time zone can move it. */
export function formatDay(day: string): string {
  const [year, month, date] = day.split('-').map(Number)
  if (!year || !month || !date) return day
  return dateFormat.format(new Date(year, month - 1, date))
}

/**
 * "76000" becomes "76,000.00" and "2.85" becomes "2.85". It works on the exact decimal text, never on a
 * floating point number, so no figure can be rounded on its way to the screen. At least two decimals.
 */
export function formatAmount(exact: string): string {
  const match = /^(-?)(\d+)(?:\.(\d+))?$/.exec(exact)
  if (match === null) return exact
  const [, sign, whole, fraction = ''] = match
  const grouped = whole.replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  return `${sign}${grouped}.${fraction.padEnd(2, '0')}`
}

const dateTimeFormat = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })

/** "2026-12-08T09:05:00Z" becomes "8 Dec, 10:05" in the reader's time zone. */
export function formatDateTime(iso: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? '' : dateTimeFormat.format(date)
}
