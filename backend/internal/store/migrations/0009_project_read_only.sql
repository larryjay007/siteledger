-- A read-only project cannot be changed through the API, only read and copied. It is how the shared
-- demo project stays exactly as a visitor first saw it, however many people use the live site.
-- A copy is an ordinary project and is never read-only.
ALTER TABLE projects ADD COLUMN read_only boolean NOT NULL DEFAULT false;

-- The shared demo is the one project that exists when this runs on the live site and on a developer's
-- copy of it. It is found by its name once, here; nothing finds a project by its name afterwards.
UPDATE projects SET read_only = true WHERE name = 'Lekki Phase 2 (SYNTHETIC DEMO)';
