-- Projects: the top-level container. Every document, transaction and discrepancy belongs to
-- one project (see docs/DATABASE.md).
--
-- The CHECK constraints repeat the rules the API enforces. The API gives people a friendly
-- message; the database is the last line of defence if anything ever skips the API.
CREATE TABLE projects (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text        NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 120),
    description text        NOT NULL DEFAULT '' CHECK (char_length(description) <= 2000),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- The project list is shown newest first.
CREATE INDEX projects_created_at_idx ON projects (created_at DESC);
