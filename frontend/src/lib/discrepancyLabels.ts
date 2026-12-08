import type { DiscrepancyEvent, DiscrepancyStatus } from '../types/api'

/** The words people see for a discrepancy's status. */
export const STATUS_LABELS: Record<DiscrepancyStatus, string> = {
  needs_review: 'Needs review',
  under_investigation: 'Under investigation',
  explained: 'Explained',
  resolved: 'Resolved',
  unable_to_determine: 'Unable to determine',
}

export const STATUS_ORDER: DiscrepancyStatus[] = ['needs_review', 'under_investigation', 'explained', 'resolved', 'unable_to_determine']

/** One line describing a history entry. The person's own note is shown separately. */
export function eventText(e: DiscrepancyEvent): string {
  switch (e.eventType) {
    case 'detected':
      return 'Flagged for review'
    case 'status_changed':
      return `Status changed from ${e.fromStatus ? STATUS_LABELS[e.fromStatus] : '?'} to ${e.toStatus ? STATUS_LABELS[e.toStatus] : '?'}`
    case 'note':
      return 'Note added'
    case 'data_changed':
      return 'The figures changed after documents were corrected or confirmed'
    case 'no_longer_found':
      return 'The documents no longer produce this finding'
    case 'found_again':
      return 'Found again in the documents'
  }
}

/** The note shown under an entry. For "detected" the note repeats the summary, so it is hidden. */
export function eventNote(e: DiscrepancyEvent): string {
  return e.eventType === 'detected' ? '' : e.note
}
