-- Notices waiting to be sent. Emails with a code are sent during the request and never stored here.
CREATE SCHEMA mail;
CREATE TABLE mail.outbox (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id     text,                   -- who, if the account still exists
  to_address  text,                   -- when it doesn't, or for the address before a change
  kind        text NOT NULL CHECK (kind IN ('email_changed','account_deleted','account_deletion_waiting',
                                            'vault_removal_waiting','email_change_waiting','vault_put_back_waiting','removal_stopped','key_changed')),
  params      jsonb NOT NULL DEFAULT '{}',  -- dates only
  attempts    int NOT NULL DEFAULT 0,
  next_try_at timestamptz NOT NULL DEFAULT now(),
  created_at  timestamptz NOT NULL DEFAULT now(),
  CHECK (user_id IS NOT NULL OR to_address IS NOT NULL)
);
CREATE INDEX ON mail.outbox (next_try_at);

-- How many emails were asked for on a day, and how many warnings left, for everybody together. So that
-- strangers can't use up the month's (internal/mail/budget.go).
CREATE TABLE mail.sent (
  day      date PRIMARY KEY,
  sign_ups int NOT NULL DEFAULT 0,
  codes    int NOT NULL DEFAULT 0,     -- the other emails that somebody can ask for. Counted also when none was sent
  warnings int NOT NULL DEFAULT 0
);

GRANT USAGE ON SCHEMA mail TO mail_app, accounts_app, vault_app;
GRANT SELECT, UPDATE, DELETE ON mail.outbox TO mail_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON mail.sent TO mail_app;
GRANT INSERT ON mail.outbox TO accounts_app, vault_app;  -- others may only add, in the same step as their change
