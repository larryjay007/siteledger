-- Lock the tables against Supabase's built-in web interface.
--
-- On Supabase every table in the "public" schema is also reachable over the internet through an
-- automatic REST API, using the project's PUBLIC "anon" key (the key that is meant to be visible in
-- web pages). Without row level security, anyone holding that key could read and change every row.
-- SiteLedger never uses that interface: only the server talks to the database, as the table owner,
-- and an owner is not subject to row level security. So the rule is: turn it ON for every table and
-- add no policies, which makes the automatic interface see nothing and change nothing.
--
-- Rule for later migrations: every new table needs  ALTER TABLE ... ENABLE ROW LEVEL SECURITY;
-- (a test fails when one is missing).
DO $$
DECLARE
    t text;
    r text;
BEGIN
    FOR t IN SELECT tablename FROM pg_tables WHERE schemaname = 'public' LOOP
        EXECUTE format('ALTER TABLE public.%I ENABLE ROW LEVEL SECURITY', t);
    END LOOP;

    -- Roles that exist only on Supabase. As a second lock, take away their privileges as well.
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON ALL TABLES IN SCHEMA public FROM %I', r);
            EXECUTE format('REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM %I', r);
            EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM %I', r);
            EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM %I', r);
        END IF;
    END LOOP;
END
$$;
