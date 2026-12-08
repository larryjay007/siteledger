-- Documents: one row per uploaded file (see docs/DATABASE.md).
--
-- The file's bytes live in file storage under stored_name. original_filename is whatever the
-- uploader called it and is only ever displayed, never used as a path.
--
-- doc_type, page_count and the status after "uploaded" are filled in by later stages, so they
-- start empty. Empty is NULL, not a guess: an unclassified document is not "unknown".
CREATE TABLE documents (
    id                  uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id          uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    original_filename   text        NOT NULL CHECK (char_length(original_filename) BETWEEN 1 AND 255),
    stored_name         text        NOT NULL UNIQUE,
    sha256              text        NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    size_bytes          bigint      NOT NULL CHECK (size_bytes > 0),
    mime_type           text        NOT NULL,
    page_count          integer     CHECK (page_count > 0),
    doc_type            text        CHECK (doc_type IN ('purchase_order', 'delivery_note', 'receiving_report', 'invoice', 'unknown')),
    doc_type_confidence numeric(4,3) CHECK (doc_type_confidence BETWEEN 0 AND 1),
    doc_type_source     text        CHECK (doc_type_source IN ('ai', 'user')),
    status              text        NOT NULL DEFAULT 'uploaded'
                                    CHECK (status IN ('uploaded', 'processing', 'ready_for_review', 'verified', 'failed')),
    status_message      text        NOT NULL DEFAULT '',
    -- Set when this file is byte-for-byte identical to one already in the project. The copy
    -- is kept and flagged, not rejected, so the person sees what happened.
    duplicate_of        uuid        REFERENCES documents (id) ON DELETE SET NULL,
    uploaded_at         timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX documents_project_idx ON documents (project_id, uploaded_at DESC);
CREATE INDEX documents_sha256_idx ON documents (sha256);
