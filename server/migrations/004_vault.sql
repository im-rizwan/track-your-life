-- Locked records and wrapped keys. The server can check only their size and shape.
--
-- Beside a record stands the day it was saved and never the time: someone with a stolen copy could
-- otherwise see when a person prays.
CREATE SCHEMA vault;

CREATE TABLE vault.vault (
  user_id             text PRIMARY KEY REFERENCES accounts.account(id) ON DELETE CASCADE,
  vault_id            uuid   NOT NULL UNIQUE,        -- chosen by the app, never changes
  version             int    NOT NULL DEFAULT 1,     -- goes up with every change to this row by the app
  key_number          int    NOT NULL CHECK (key_number >= 1),
  recovery_wrap       bytea  NOT NULL CHECK (octet_length(recovery_wrap) BETWEEN 61 AND 256),
  id_wrap             bytea  NOT NULL CHECK (octet_length(id_wrap) BETWEEN 61 AND 256),
  previous_wrap       bytea  CHECK (octet_length(previous_wrap) BETWEEN 61 AND 256),
  write_token_hash    bytea  NOT NULL CHECK (octet_length(write_token_hash) = 32),
  previous_token_hash bytea  CHECK (octet_length(previous_token_hash) = 32),  -- only to answer KEY_REPLACED
  last_revision       bigint NOT NULL DEFAULT 0,     -- one counter for the account, given out under this row's lock
  used_bytes          bigint NOT NULL DEFAULT 0,     -- present records
  older_bytes         bigint NOT NULL DEFAULT 0,     -- older copies; above the limit the oldest go first
  written_on          date,                          -- with written_bytes: how much was saved today
  written_bytes       bigint NOT NULL DEFAULT 0,
  removal_held_until  timestamptz,                   -- set when a device with the key stops a waiting removal
  created_at          timestamptz NOT NULL DEFAULT now()
);

-- Waiting removals of a vault or of the whole account, in one place.
CREATE TABLE vault.removal (
  user_id      text PRIMARY KEY REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('vault','account')),  -- 'account' replaces 'vault', never the other way
  requested_at timestamptz NOT NULL DEFAULT now(),
  due_at       timestamptz NOT NULL,
  notified_at  timestamptz                            -- set by Mail when the notice was really handed over
);
CREATE INDEX ON vault.removal (due_at);

-- Remembers that a vault was removed on purpose, and which.
CREATE TABLE vault.gone (
  user_id    text NOT NULL REFERENCES accounts.account(id) ON DELETE CASCADE,
  vault_id   uuid NOT NULL,
  removed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, vault_id)
);

CREATE TABLE vault.record (
  user_id    text   NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  id         bytea  NOT NULL CHECK (octet_length(id) = 16),
  revision   bigint NOT NULL,
  key_number int    NOT NULL,
  box        bytea  NOT NULL CHECK (octet_length(box) IN (4096, 16384, 65536)),  -- the format's three sizes
  set_aside  boolean NOT NULL DEFAULT false,         -- nobody can open it any more, so a key change doesn't wait for it
  saved_on   date NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')::date,
  PRIMARY KEY (user_id, id)
);
CREATE UNIQUE INDEX ON vault.record (user_id, revision);
ALTER TABLE vault.record ALTER COLUMN box SET STORAGE EXTERNAL;  -- locked data doesn't get smaller

-- Replaced copies: the 5 newest, and the last one saved on each earlier day, for 30 days.
CREATE TABLE vault.older (
  user_id     text   NOT NULL,
  id          bytea  NOT NULL,
  revision    bigint NOT NULL,
  key_number  int    NOT NULL,
  box         bytea  NOT NULL,
  saved_on    date NOT NULL,                          -- the day this copy was the new one
  replaced_on date NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')::date,
  PRIMARY KEY (user_id, id, revision),
  FOREIGN KEY (user_id, id) REFERENCES vault.record(user_id, id) ON DELETE CASCADE
);
CREATE INDEX ON vault.older (replaced_on);
ALTER TABLE vault.older ALTER COLUMN box SET STORAGE EXTERNAL;

-- The account key on its way to a new device, locked with a one-time code. Ten minutes.
CREATE TABLE vault.transfer (
  user_id    text  NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  id         bytea NOT NULL CHECK (octet_length(id) = 16),
  box        bytea NOT NULL CHECK (octet_length(box) BETWEEN 61 AND 256),
  expires_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, id)
);
CREATE INDEX ON vault.transfer (expires_at);

GRANT USAGE ON SCHEMA vault TO vault_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA vault TO vault_app;

-- Mail notes when the notice about a waiting removal was really handed over. Nothing is removed before.
GRANT USAGE ON SCHEMA vault TO mail_app;
GRANT SELECT (user_id, due_at), UPDATE (notified_at) ON vault.removal TO mail_app;
