import { useState } from 'react'
import { documentFileUrl } from '../api/client'
import { splitAroundQuote } from '../lib/highlight'
import type { PageText } from '../types/api'

/** What to highlight in the page text: the exact words a value was read from. */
export interface Highlight {
  page: number
  quote: string
}

interface Props {
  projectId: string
  documentId: string
  pages: PageText[]
  /** The original's type: "application/pdf", or "image/jpeg" / "image/png" for a photo of a page. */
  mimeType: string
  highlight: Highlight | null
  /** 'pdf' or 'text'. The parent switches to 'text' when a person asks to see a value's source. */
  view: 'pdf' | 'text'
  onViewChange: (view: 'pdf' | 'text') => void
}

/**
 * The document itself, beside the values. Two views of the same file: the original (a PDF, or a
 * photo of a page), and the text read from it, where the words behind a value are highlighted so
 * it can be checked.
 */
export function SourceViewer({ projectId, documentId, pages, mimeType, highlight, view, onViewChange }: Props) {
  const [pdfFailed, setPdfFailed] = useState(false)
  const url = documentFileUrl(projectId, documentId)
  const isPhoto = mimeType.startsWith('image/')

  return (
    <section className="source" aria-label="The document">
      <div className="source__tabs" role="tablist">
        <button type="button" role="tab" aria-selected={view === 'pdf'} onClick={() => onViewChange('pdf')}>
          {isPhoto ? 'Original photo' : 'Original PDF'}
        </button>
        <button type="button" role="tab" aria-selected={view === 'text'} onClick={() => onViewChange('text')}>
          Text we read
        </button>
        <a href={url} target="_blank" rel="noreferrer" className="source__open">
          Open in a new tab
        </a>
      </div>

      {isPhoto && (
        <p className="source__photo-note">
          Read from a photo, so the text was written out by the model. Check every figure against the photo before you
          confirm.
        </p>
      )}

      {view === 'pdf' && isPhoto ? (
        <div className="source__pane source__photo">
          <img src={url} alt="The photographed page" />
        </div>
      ) : view === 'pdf' ? (
        <div className="source__pane">
          {pdfFailed ? (
            <p className="muted">Your browser did not show the PDF here. Use “Open in a new tab”.</p>
          ) : (
            <iframe title="The original document" src={url} className="source__frame" onError={() => setPdfFailed(true)} />
          )}
        </div>
      ) : (
        <div className="source__pane source__text">
          {pages.length === 0 && <p className="muted">No text was read from this document.</p>}
          {pages.map((page) => (
            <div key={page.pageNumber} id={`page-${page.pageNumber}`}>
              <h3 className="source__page">Page {page.pageNumber}</h3>
              <pre>
                {highlight !== null && highlight.page === page.pageNumber
                  ? splitAroundQuote(page.text, highlight.quote).map((piece, i) =>
                      piece.match ? (
                        <mark key={i} ref={(el) => el?.scrollIntoView({ block: 'center' })}>
                          {piece.text}
                        </mark>
                      ) : (
                        <span key={i}>{piece.text}</span>
                      ),
                    )
                  : page.text}
              </pre>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}
