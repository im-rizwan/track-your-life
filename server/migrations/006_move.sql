-- Moving accounts from the old server. Temporary: goes away with it.
CREATE SCHEMA move;
CREATE TABLE move.account (           -- no row: open. back: open again after it had moved
  user_id           text PRIMARY KEY REFERENCES public."User"(id) ON DELETE CASCADE,
  state             text NOT NULL CHECK (state IN ('frozen','moved','back')),
  freeze_id         uuid,             -- chosen by the app, so a lost answer can be asked for again
  frozen_at         timestamptz,
  frozen_until      timestamptz,
  moved_at          timestamptz,
  copies_deleted_at timestamptz,
  CHECK (state <> 'frozen' OR (freeze_id IS NOT NULL AND frozen_at IS NOT NULL AND frozen_until IS NOT NULL))
);
GRANT USAGE ON SCHEMA move TO vault_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON move.account TO vault_app;
