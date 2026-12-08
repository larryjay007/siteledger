-- What a person decided about a suggested match.
--
-- Matching itself is not stored: groups are worked out again from the documents' printed
-- references every time, so correcting a reference regroups the documents by itself and no
-- stale group is left behind. Only the person's decisions need to survive:
--
--   confirmed  "this invoice belongs to purchase PO/LKP2/0145" (a document has at most one)
--   rejected   "it does not belong to that one": remembered, so it is not suggested again
--
-- transaction_key names the purchase the way the matcher does ("po:POLKP20145"). If the
-- references change so that key no longer exists, the decision simply stops applying.

CREATE TABLE match_decisions (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id      uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    document_id     uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    transaction_key text        NOT NULL CHECK (transaction_key <> ''),
    decision        text        NOT NULL CHECK (decision IN ('confirmed', 'rejected')),
    decided_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (document_id, transaction_key)
);

CREATE INDEX match_decisions_project_idx ON match_decisions (project_id);

-- A document is confirmed into at most one purchase.
CREATE UNIQUE INDEX match_decisions_one_confirmed_idx
    ON match_decisions (document_id) WHERE decision = 'confirmed';
