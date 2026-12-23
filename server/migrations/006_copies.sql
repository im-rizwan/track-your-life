-- Whoever makes the nightly copies can read every table and change nothing. A new table needs a line here,
-- in its own migration; a test says so.
GRANT USAGE ON SCHEMA platform, accounts, mail, vault, catalogue TO copies_app;
GRANT SELECT ON ALL TABLES IN SCHEMA platform, accounts, mail, vault, catalogue TO copies_app;
GRANT SELECT ON ALL SEQUENCES IN SCHEMA platform, accounts, mail, vault, catalogue TO copies_app;
