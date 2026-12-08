import { Link } from 'react-router-dom'
import { documentFileUrl } from '../api/client'
import { documentStatusLabel, documentTypeLabel } from '../lib/documentLabels'
import { formatDate, formatFileSize } from '../lib/format'
import type { DocumentRecord } from '../types/api'

interface Props {
  documents: DocumentRecord[]
}

/** A project's documents, newest first. */
export function DocumentList({ documents }: Props) {
  const nameOf = new Map(documents.map((d) => [d.id, d.originalFilename]))
  const refOf = new Map(documents.map((d) => [d.id, d.reference]))
  return (
    <div className="doc-table-wrap">
      <table className="doc-table">
        <thead>
          <tr>
            <th scope="col">File</th>
            <th scope="col">Type</th>
            <th scope="col">Status</th>
            <th scope="col">Pages</th>
            <th scope="col">Size</th>
            <th scope="col">Uploaded</th>
          </tr>
        </thead>
        <tbody>
          {documents.map((doc) => (
            <tr key={doc.id}>
              <td>
                <Link to={`/projects/${doc.projectId}/documents/${doc.id}`}>{doc.originalFilename}</Link>{' '}
                <a href={documentFileUrl(doc.projectId, doc.id)} target="_blank" rel="noreferrer" className="doc-pdf-link">
                  PDF
                </a>
                {typeof doc.reference === 'string' && doc.reference !== '' && (
                  <p className="doc-ref">
                    <span className="muted">No.</span> {doc.reference}
                  </p>
                )}
                {doc.duplicateOf !== null && (
                  <p className="doc-flag">
                    Identical to an earlier upload
                    {nameOf.has(doc.duplicateOf)
                      ? `: ${nameOf.get(doc.duplicateOf)}${refOf.get(doc.duplicateOf) ? ` (${refOf.get(doc.duplicateOf)})` : ''}`
                      : ''}
                    . It is kept and flagged
                    so it can be counted once.
                  </p>
                )}
              </td>
              <td className={doc.docType === null ? 'muted' : undefined}>{documentTypeLabel(doc.docType)}</td>
              <td>
                {documentStatusLabel(doc.status)}
                {doc.status === 'failed' && doc.statusMessage !== '' && <p className="doc-problem">{doc.statusMessage}</p>}
              </td>
              <td>{doc.pageCount ?? '–'}</td>
              <td>{formatFileSize(doc.sizeBytes)}</td>
              <td>{formatDate(doc.uploadedAt)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
