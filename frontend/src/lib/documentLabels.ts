import type { DocumentStatus, DocumentType, FieldName, ValueSource } from '../types/api'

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


/** Header fields in the order they are shown, with plain-language labels. */
export const FIELD_LABELS: { name: FieldName; label: string; hint: string }[] = [
  { name: 'reference', label: 'Document number', hint: 'The number printed on this document' },
  { name: 'supplier_name', label: 'Supplier', hint: 'As written on this document' },
  { name: 'document_date', label: 'Date', hint: 'For example 7 Dec 2026' },
  { name: 'project', label: 'Project or site', hint: '' },
  { name: 'po_reference', label: 'Purchase order number', hint: 'The order this document refers to' },
  { name: 'delivery_note_reference', label: 'Delivery note number', hint: 'The delivery note this document refers to' },
  { name: 'scheduled_delivery_date', label: 'Later delivery date', hint: 'Only if the document promises one' },
  { name: 'remarks', label: 'Remarks', hint: '' },
  { name: 'total_amount', label: 'Total amount', hint: 'As printed, for example 950,000.00' },
]

export const DOCUMENT_TYPES: { value: DocumentType; label: string }[] = [
  { value: 'purchase_order', label: 'Purchase order' },
  { value: 'delivery_note', label: 'Delivery note' },
  { value: 'receiving_report', label: 'Receiving report' },
  { value: 'invoice', label: 'Invoice' },
]

export function sourceLabel(source: ValueSource): string {
  switch (source) {
    case 'ai':
      return 'Read from the document'
    case 'user_corrected':
      return 'Corrected by you'
    case 'manual':
      return 'Entered by you'
  }
}
