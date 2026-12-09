-- Investigations: what the Investigator agent did about one finding, and what it reported.
--
-- An investigation is AI output. It is kept apart from a person's notes and decisions (which live in
-- discrepancy_events) and it never changes a discrepancy's status. Each step is saved while the run is
-- going, so a page that asks again sees the real progress.
--
-- data_signature fingerprints the confirmed data the agent looked at (the finding, its purchase's totals and
-- the purchase's documents' confirmed values). When the data now has a different signature, the investigation
-- is shown as out of date: it describes records that have since changed. It is never deleted for that.
--
-- steps, facts and report are JSON the program wrote (see internal/agent). report is NULL until the agent
-- has finished and its report has passed the program's checks.
--
-- A copy of a project does not copy its investigations: they describe the original's data and were paid for
-- with its model calls.

CREATE TABLE investigations (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    discrepancy_id uuid        NOT NULL REFERENCES discrepancies (id) ON DELETE CASCADE,
    status         text        NOT NULL DEFAULT 'running' CHECK (status IN (
                       'running', 'completed', 'stopped_early', 'failed', 'interrupted')),
    data_signature text        NOT NULL CHECK (data_signature <> ''),
    prompt_version text        NOT NULL CHECK (prompt_version <> ''),
    model          text        NOT NULL DEFAULT '',
    calls_used     integer     NOT NULL DEFAULT 0 CHECK (calls_used >= 0),
    steps          jsonb       NOT NULL DEFAULT '[]'::jsonb,
    facts          jsonb       NOT NULL DEFAULT '[]'::jsonb,
    report         jsonb,
    reason         text        NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    finished_at    timestamptz
);

CREATE INDEX investigations_discrepancy_idx ON investigations (discrepancy_id, created_at DESC);
CREATE INDEX investigations_created_idx ON investigations (created_at);

-- Only one investigation runs at a time, anywhere: the model's free quota is shared by everyone.
-- The database enforces it, so two requests at once cannot both start one.
CREATE UNIQUE INDEX investigations_one_running ON investigations ((true)) WHERE status = 'running';

ALTER TABLE investigations ENABLE ROW LEVEL SECURITY;
