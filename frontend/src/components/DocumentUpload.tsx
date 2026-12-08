import { useRef, useState } from 'react'
import type { ChangeEvent, DragEvent } from 'react'
import { errorText, uploadDocument } from '../api/client'
import { formatFileSize } from '../lib/format'

const MAX_BYTES = 20 * 1024 * 1024

type UploadState =
  | { kind: 'waiting' }
  | { kind: 'uploading'; fraction: number }
  | { kind: 'done' }
  | { kind: 'failed'; message: string }

interface UploadItem {
  key: number
  name: string
  size: number
  state: UploadState
}

interface Props {
  projectId: string
  /** Called after each file is stored, so the list of documents can refresh. */
  onUploaded: () => void
}

/**
 * The upload box: choose files or drop them. Files go up one at a time so that progress is
 * clear and one bad file does not stop the others.
 *
 * The server is the real judge of what is acceptable (it reads the file's content). The
 * checks here only save a pointless upload and give an instant, specific message.
 */
export function DocumentUpload({ projectId, onUploaded }: Props) {
  const [items, setItems] = useState<UploadItem[]>([])
  const [dragging, setDragging] = useState(false)
  const [busy, setBusy] = useState(false)
  const nextKey = useRef(1)
  const input = useRef<HTMLInputElement>(null)

  function update(key: number, state: UploadState) {
    setItems((current) => current.map((item) => (item.key === key ? { ...item, state } : item)))
  }

  async function uploadAll(files: File[]) {
    if (files.length === 0 || busy) return
    const added: { item: UploadItem; file: File }[] = files.map((file) => {
      const problem = quickCheck(file)
      return {
        file,
        item: {
          key: nextKey.current++,
          name: file.name,
          size: file.size,
          state: problem ? { kind: 'failed', message: problem } : { kind: 'waiting' },
        },
      }
    })
    setItems((current) => [...added.map((a) => a.item), ...current])
    setBusy(true)
    for (const { item, file } of added) {
      if (item.state.kind === 'failed') continue
      update(item.key, { kind: 'uploading', fraction: 0 })
      try {
        await uploadDocument(projectId, file, (fraction) => update(item.key, { kind: 'uploading', fraction }))
        update(item.key, { kind: 'done' })
        onUploaded()
      } catch (error) {
        update(item.key, { kind: 'failed', message: errorText(error) })
      }
    }
    setBusy(false)
  }

  function onChoose(event: ChangeEvent<HTMLInputElement>) {
    const chosen = Array.from(event.target.files ?? [])
    // Reset so choosing the same file again still triggers a change.
    event.target.value = ''
    void uploadAll(chosen)
  }

  function onDrop(event: DragEvent<HTMLDivElement>) {
    event.preventDefault()
    setDragging(false)
    void uploadAll(Array.from(event.dataTransfer.files))
  }

  return (
    <div>
      <div
        className={`dropzone${dragging ? ' dropzone--active' : ''}`}
        onDragOver={(event) => {
          event.preventDefault()
          setDragging(true)
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
      >
        <p className="dropzone__title">Drop PDF files here</p>
        <p className="dropzone__hint">Purchase orders, delivery notes, receiving reports and invoices. Up to 20 MB each.</p>
        <button type="button" className="button button--primary" disabled={busy} onClick={() => input.current?.click()}>
          {busy ? 'Uploading…' : 'Choose files'}
        </button>
        <input
          ref={input}
          type="file"
          accept="application/pdf,.pdf"
          multiple
          hidden
          onChange={onChoose}
          aria-label="Choose PDF files to upload"
        />
      </div>

      {items.length > 0 && (
        <ul className="upload-list" aria-label="Uploads in this visit">
          {items.map((item) => (
            <li key={item.key} className={`upload upload--${item.state.kind}`}>
              <span className="upload__name">{item.name}</span>
              <span className="upload__size">{formatFileSize(item.size)}</span>
              <UploadStatus state={item.state} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function UploadStatus({ state }: { state: UploadState }) {
  switch (state.kind) {
    case 'waiting':
      return <span className="upload__status">Waiting…</span>
    case 'uploading': {
      const percent = Math.round(state.fraction * 100)
      return (
        <span className="upload__status">
          <progress max={100} value={percent} aria-label="Upload progress" /> {percent}%
        </span>
      )
    }
    case 'done':
      return <span className="upload__status upload__status--ok">Uploaded</span>
    case 'failed':
      return (
        <span className="upload__status upload__status--bad" role="alert">
          {state.message}
        </span>
      )
  }
}

/** Returns a plain-language reason the file should not be sent, or null if it looks fine. */
function quickCheck(file: File): string | null {
  if (file.size === 0) return 'This file is empty.'
  if (file.size > MAX_BYTES) return `This file is ${formatFileSize(file.size)}. The limit is 20 MB.`
  const looksLikePdf = file.type === 'application/pdf' || file.name.toLowerCase().endsWith('.pdf')
  if (!looksLikePdf) return 'This is not a PDF. Only PDF files can be uploaded.'
  return null
}
