import { useState } from 'react'
import { sourceLabel } from '../lib/documentLabels'
import { useReadOnly } from '../lib/readOnly'
import type { LineItem, LineItemInput } from '../types/api'

const EMPTY: LineItemInput = { description: '', specification: '', unit: '', poReference: '', quantity: '', unitPrice: '', total: '' }

interface Props {
  items: LineItem[]
  busy: boolean
  onSave: (id: string, input: LineItemInput) => Promise<boolean>
  onAdd: (input: LineItemInput) => Promise<boolean>
  onRemove: (id: string) => void
  onShowSource: (page: number, quote: string) => void
}

/** The material rows. Numbers are shown as printed; the program reads them into exact values. */
export function LineItemsEditor({ items, busy, onSave, onAdd, onRemove, onShowSource }: Props) {
  const [adding, setAdding] = useState<LineItemInput | null>(null)
  const readOnly = useReadOnly()

  return (
    <div>
      {items.length === 0 && <p className="muted">No material rows were read. Add the rows from the document.</p>}
      {items.length > 0 && (
        <div className="doc-table-wrap">
          <table className="doc-table items">
            <thead>
              <tr>
                <th scope="col">#</th>
                <th scope="col">Material</th>
                <th scope="col">Unit</th>
                <th scope="col">Quantity</th>
                <th scope="col">Unit price</th>
                <th scope="col">Amount</th>
                <th scope="col">
                  <span className="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => (
                <ItemRow key={`${item.id}:${item.source}:${item.description}:${item.rawQuantity}:${item.rawUnitPrice}:${item.rawTotal}:${item.unit}`} item={item} busy={busy} onSave={onSave} onRemove={onRemove} onShowSource={onShowSource} />
              ))}
            </tbody>
          </table>
        </div>
      )}

      {readOnly ? null : adding === null ? (
        <button type="button" className="button button--secondary button--small" onClick={() => setAdding(EMPTY)}>
          Add a row
        </button>
      ) : (
        <form
          className="add-row"
          onSubmit={(e) => {
            e.preventDefault()
            // The form closes only when the row was accepted, so a refused row can be fixed.
            void onAdd(adding).then((ok) => {
              if (ok) setAdding(null)
            })
          }}
        >
          <h3>New row</h3>
          <ItemInputs value={adding} onChange={setAdding} idPrefix="new" />
          <div className="add-row__actions">
            <button type="submit" className="button button--primary button--small" disabled={busy || adding.description.trim() === ''}>
              Add row
            </button>
            <button type="button" className="button button--secondary button--small" onClick={() => setAdding(null)}>
              Cancel
            </button>
          </div>
        </form>
      )}
    </div>
  )
}

function inputFrom(item: LineItem): LineItemInput {
  return {
    description: item.description,
    specification: item.specification,
    unit: item.unit,
    poReference: item.poReference,
    quantity: item.rawQuantity,
    unitPrice: item.rawUnitPrice,
    total: item.rawTotal,
  }
}

interface ItemRowProps {
  item: LineItem
  busy: boolean
  onSave: (id: string, input: LineItemInput) => Promise<boolean>
  onRemove: (id: string) => void
  onShowSource: (page: number, quote: string) => void
}

function ItemRow({ item, busy, onSave, onRemove, onShowSource }: ItemRowProps) {
  const readOnly = useReadOnly()
  const original = inputFrom(item)
  const [draft, setDraft] = useState<LineItemInput>(original)
  const changed = (Object.keys(original) as (keyof LineItemInput)[]).some((k) => draft[k].trim() !== original[k])

  return (
    <tr>
      <td>{item.lineNumber}</td>
      <td colSpan={5}>
        <ItemInputs value={draft} onChange={setDraft} idPrefix={`row-${item.id}`} compact />
        <p className="field-row__note">
          <span className={`source-tag source-tag--${item.source}`}>{sourceLabel(item.source)}</span>
          {item.sourcePage !== null && item.sourceExcerpt !== '' && (
            <>
              {' '}
              <button type="button" className="link-button" onClick={() => onShowSource(item.sourcePage ?? 1, item.sourceExcerpt)}>
                Show on page {item.sourcePage}
              </button>
            </>
          )}
        </p>
      </td>
      <td className="items__actions">
        {changed && !readOnly && (
          <button type="button" className="button button--primary button--small" disabled={busy || draft.description.trim() === ''} onClick={() => void onSave(item.id, draft)}>
            Save
          </button>
        )}
        {!readOnly && (
          <button type="button" className="link-button link-button--danger" disabled={busy} onClick={() => onRemove(item.id)}>
            Remove
          </button>
        )}
      </td>
    </tr>
  )
}

interface InputsProps {
  value: LineItemInput
  onChange: (v: LineItemInput) => void
  idPrefix: string
  compact?: boolean
}

function ItemInputs({ value, onChange, idPrefix, compact }: InputsProps) {
  const readOnly = useReadOnly()
  const cells: { key: keyof LineItemInput; label: string; className: string }[] = [
    { key: 'description', label: 'Material', className: 'cell--wide' },
    { key: 'unit', label: 'Unit', className: 'cell--narrow' },
    { key: 'quantity', label: 'Quantity', className: 'cell--narrow' },
    { key: 'unitPrice', label: 'Unit price', className: 'cell--narrow' },
    { key: 'total', label: 'Amount', className: 'cell--narrow' },
  ]
  return (
    <div className={`item-inputs${compact ? ' item-inputs--compact' : ''}`}>
      {cells.map(({ key, label, className }) => (
        <div key={key} className={`item-inputs__cell ${className}`}>
          <label htmlFor={`${idPrefix}-${key}`} className={compact ? 'visually-hidden' : undefined}>
            {label}
          </label>
          <input id={`${idPrefix}-${key}`} value={value[key]} placeholder={label} readOnly={readOnly} onChange={(e) => onChange({ ...value, [key]: e.target.value })} />
        </div>
      ))}
      <div className="item-inputs__cell cell--full">
        <label htmlFor={`${idPrefix}-specification`} className={compact ? 'visually-hidden' : undefined}>
          Specification
        </label>
        <input id={`${idPrefix}-specification`} value={value.specification} placeholder="Specification (if printed)" readOnly={readOnly} onChange={(e) => onChange({ ...value, specification: e.target.value })} />
      </div>
      <div className="item-inputs__cell cell--full">
        <label htmlFor={`${idPrefix}-poReference`} className={compact ? 'visually-hidden' : undefined}>
          Purchase order of this row
        </label>
        <input
          id={`${idPrefix}-poReference`}
          value={value.poReference}
          placeholder="Purchase order of this row (only if the row names one)"
          readOnly={readOnly}
          onChange={(e) => onChange({ ...value, poReference: e.target.value })}
        />
      </div>
    </div>
  )
}
