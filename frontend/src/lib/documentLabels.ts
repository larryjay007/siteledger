import type { DocumentStatus, DocumentType } from '../types/api'

/** The words people see for a document's type. null means no one has classified it yet. */
export function documentTypeLabel(type: DocumentType | null): string {
  switch (type) {
    case 'purchase_order':
      return 'Purchase order'
    case 'delivery_note':
      return 'Delivery note'
    case 'receiving_report':
      return 'Receiving report'
    case 'invoice':
      return 'Invoice'
    case 'unknown':
      return 'Type unclear'
    case null:
      return 'Not classified yet'
  }
}

export function documentStatusLabel(status: DocumentStatus): string {
  switch (status) {
    case 'uploaded':
      return 'Uploaded'
    case 'processing':
      return 'Being read'
    case 'ready_for_review':
      return 'Ready for review'
    case 'verified':
      return 'Verified'
    case 'failed':
      return 'Could not be read'
  }
}
