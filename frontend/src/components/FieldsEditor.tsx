import { useState } from 'react'
import { FIELD_LABELS, sourceLabel } from '../lib/documentLabels'
import { useReadOnly } from '../lib/readOnly'
import type { FieldName, FieldValue } from '../types/api'

interface Props {
  fields: FieldValue[]
  busy: boolean
  onSave: (name: FieldName, value: string) => Promise<boolean>
  onShowSource: (page: number, quote: string) => void
}

/** The header values of a document. Each can be corrected, and each shows where it came from. */
export function FieldsEditor({ fields, busy, onSave, onShowSource }: Props) {
  const byName = new Map(fields.map((f) => [f.name, f]))
  return (
    <div className="fields">
      {FIELD_LABELS.map(({ name, label, hint }) => (
        <FieldRow key={name} name={name} label={label} hint={hint} field={byName.get(name)} busy={busy} onSave={onSave} onShowSource={onShowSource} />
      ))}
    </div>
  )
}

interface RowProps {
  name: FieldName
  label: string
  hint: string
  field: FieldValue | undefined
  busy: boolean
  onSave: (name: FieldName, value: string) => Promise<boolean>
  onShowSource: (page: number, quote: string) => void
}

function FieldRow({ name, label, hint, field, busy, onSave, onShowSource }: RowProps) {
  const readOnly = useReadOnly()
  const current = field?.value ?? ''
  // The text being typed. null means "not changed": show the stored value. Keeping the draft
  // separate means a refresh from the server never overwrites what someone is typing.
  const [draft, setDraft] = useState<string | null>(null)
  const shown = draft ?? current
  const changed = draft !== null && draft.trim() !== current

  // The draft is cleared only when the save worked. If the server refuses the value, what was
  // typed stays in the box, so it can be fixed instead of typed again.
  async function save() {
    if (await onSave(name, shown.trim())) setDraft(null)
  }

  const inputId = `field-${name}`
  return (
    <div className="field-row">
      <label htmlFor={inputId}>{label}</label>
      <div className="field-row__input">
        <input
          id={inputId}
          value={shown}
          placeholder={field === undefined ? 'Not found in the document' : ''}
          aria-describedby={`${inputId}-note`}
          readOnly={readOnly}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && changed) void save()
          }}
        />
        {changed && !readOnly && (
          <button type="button" className="button button--primary button--small" disabled={busy} onClick={() => void save()}>
            Save
          </button>
        )}
      </div>
      <p className="field-row__note" id={`${inputId}-note`}>
        {field === undefined ? (
          hint
        ) : (
          <>
            <span className={`source-tag source-tag--${field.source}`}>{sourceLabel(field.source)}</span>
            {field.source === 'user_corrected' && field.originalValue !== null && <> (it read “{field.originalValue}”)</>}
            {field.sourcePage !== null && field.sourceExcerpt !== '' && (
              <>
                {' '}
                <button type="button" className="link-button" onClick={() => onShowSource(field.sourcePage ?? 1, field.sourceExcerpt)}>
                  Show on page {field.sourcePage}
                </button>
              </>
            )}
          </>
        )}
      </p>
    </div>
  )
}
