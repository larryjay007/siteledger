-- What was read from a document: the model's runs, the header values and the material rows.
--
-- Every value keeps where it came from: the page and the exact words. A person's correction
-- changes the current value but never erases what the model said (original_value / original).
-- Missing is NULL, never 0 or a guess.

-- One row per model run. Never edited, so a result can always be explained afterwards.
CREATE TABLE extractions (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id      uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    provider         text        NOT NULL,
    model            text        NOT NULL DEFAULT '',
    prompt_version   text        NOT NULL,
    status           text        NOT NULL CHECK (status IN ('ok', 'failed')),
    raw_response     text        NOT NULL DEFAULT '',
    error            text        NOT NULL DEFAULT '',
    warnings         jsonb       NOT NULL DEFAULT '[]',
    doc_type_quote   text        NOT NULL DEFAULT '',
    doc_type_page    integer,
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX extractions_document_idx ON extractions (document_id, created_at DESC);

-- Header values: reference, supplier, date and so on. One per name per document.
CREATE TABLE document_fields (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id     uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    field_name      text        NOT NULL CHECK (field_name IN (
                        'reference', 'supplier_name', 'document_date', 'project', 'po_reference',
                        'delivery_note_reference', 'scheduled_delivery_date', 'remarks', 'total_amount')),
    value           text        NOT NULL,
    -- What the model returned. NULL when a person entered the value by hand.
    original_value  text,
    -- The value in a computable form ("2026-12-07", "950000.0000"); empty when not applicable.
    normalized      text        NOT NULL DEFAULT '',
    source          text        NOT NULL CHECK (source IN ('ai', 'user_corrected', 'manual')),
    verified        boolean     NOT NULL DEFAULT false,
    source_page     integer     CHECK (source_page > 0),
    source_excerpt  text        NOT NULL DEFAULT '',
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (document_id, field_name)
);

-- Material rows. Quantities and money are NUMERIC and are read into exact fractions in Go.
CREATE TABLE line_items (
    id              uuid         PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id     uuid         NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    line_number     integer      NOT NULL CHECK (line_number > 0),
    description     text         NOT NULL CHECK (char_length(btrim(description)) > 0),
    specification   text         NOT NULL DEFAULT '',
    unit            text         NOT NULL DEFAULT '',
    quantity        numeric(18,4) CHECK (quantity >= 0),
    unit_price      numeric(18,4) CHECK (unit_price >= 0),
    total           numeric(18,4) CHECK (total >= 0),
    currency        text         NOT NULL DEFAULT 'NGN',
    -- The numbers as printed, kept beside the parsed ones so a person can see what was read.
    raw_quantity    text         NOT NULL DEFAULT '',
    raw_unit_price  text         NOT NULL DEFAULT '',
    raw_total       text         NOT NULL DEFAULT '',
    source          text         NOT NULL CHECK (source IN ('ai', 'user_corrected', 'manual')),
    verified        boolean      NOT NULL DEFAULT false,
    source_page     integer      CHECK (source_page > 0),
    source_excerpt  text         NOT NULL DEFAULT '',
    -- The row exactly as first read by the model; NULL for rows a person added.
    original        jsonb,
    updated_at      timestamptz  NOT NULL DEFAULT now(),
    UNIQUE (document_id, line_number)
);
