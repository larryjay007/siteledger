-- Discrepancies: what the reconciler found that a person should look at, and what the person
-- decided about each.
--
-- The reconciler works its findings out again from the confirmed documents every time. A row
-- here exists so that a person's status and notes have something to hang on, and so that the
-- evidence (document, page, quoted text) is kept as it was last seen. Re-running the
-- reconciler updates a row it already knows (same project + fingerprint) and NEVER touches
-- its status: a person's decision is not overwritten by new data.
--
-- A finding the documents no longer produce (for example after a correction) is kept and
-- marked active = false, not deleted: the person's notes and the history stay readable, and
-- the status comes back if the finding does.
--
-- transaction_key names the purchase the way the matcher does ("po:POLKP20145"); purchases
-- are not stored (see 0005).
--
-- Quantities are NUMERIC and read into exact fractions in Go. Never floating point.

CREATE TABLE discrepancies (
    id                uuid          PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        uuid          NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    transaction_key   text          NOT NULL CHECK (transaction_key <> ''),
    transaction_label text          NOT NULL,
    fingerprint       text          NOT NULL CHECK (fingerprint <> ''),
    kind              text          NOT NULL CHECK (kind IN (
                          'quantity_mismatch', 'price_mismatch', 'amount_mismatch',
                          'missing_document', 'possible_duplicate', 'conflicting_reference')),
    priority          text          NOT NULL CHECK (priority IN ('low', 'medium', 'high')),
    status            text          NOT NULL DEFAULT 'needs_review' CHECK (status IN (
                          'needs_review', 'under_investigation', 'explained', 'resolved', 'unable_to_determine')),
    summary           text          NOT NULL,
    material          text          NOT NULL DEFAULT '',
    unit              text          NOT NULL DEFAULT '',
    expected          numeric(18,4),
    actual            numeric(18,4),
    difference        numeric(18,4),
    -- [{documentId, filename, lineItemId, page, excerpt, field, value}, ...] as last seen
    evidence          jsonb         NOT NULL DEFAULT '[]'::jsonb,
    active            boolean       NOT NULL DEFAULT true,
    detected_at       timestamptz   NOT NULL DEFAULT now(),
    last_seen_at      timestamptz   NOT NULL DEFAULT now(),
    updated_at        timestamptz   NOT NULL DEFAULT now(),
    UNIQUE (project_id, fingerprint)
);

CREATE INDEX discrepancies_project_status_idx ON discrepancies (project_id, status);

-- Append-only history. A row is never updated or deleted by the program.
CREATE TABLE discrepancy_events (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    discrepancy_id uuid        NOT NULL REFERENCES discrepancies (id) ON DELETE CASCADE,
    event_type     text        NOT NULL CHECK (event_type IN (
                       'detected', 'status_changed', 'note', 'data_changed', 'no_longer_found', 'found_again')),
    from_status    text        CHECK (from_status IN ('needs_review', 'under_investigation', 'explained', 'resolved', 'unable_to_determine')),
    to_status      text        CHECK (to_status IN ('needs_review', 'under_investigation', 'explained', 'resolved', 'unable_to_determine')),
    note           text        NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX discrepancy_events_discrepancy_idx ON discrepancy_events (discrepancy_id, created_at);
