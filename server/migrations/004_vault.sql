-- Locked records and wrapped keys. The server can check only their size and shape.
--
-- Nothing here may show how often or at what time something was saved. Someone with a stolen copy could
-- otherwise see when a person prays, or which days were quiet. So no time and no date stands beside a
-- present box. Not even the date: the server's day begins at half past five in the morning in India, so
-- it would show who opens the app for Fajr. Older copies have the week, to delete them after 30 days.
-- Before you add a column, read "When something is saved" in ENCRYPTION.md.
CREATE SCHEMA vault;

CREATE TABLE vault.vault (
  user_id             text PRIMARY KEY REFERENCES accounts.account(id) ON DELETE CASCADE,
  vault_id            uuid   NOT NULL UNIQUE,        -- chosen by the app, never changes
  version             int    NOT NULL DEFAULT 1,     -- goes up with every change of the keys
  key_number          int    NOT NULL CHECK (key_number >= 1),
  recovery_wrap       bytea  NOT NULL CHECK (octet_length(recovery_wrap) BETWEEN 61 AND 256),
  previous_wrap       bytea  CHECK (octet_length(previous_wrap) BETWEEN 61 AND 256),  -- set while a key change isn't finished
  write_token_hash    bytea  NOT NULL CHECK (octet_length(write_token_hash) = 32),
  previous_token_hash bytea  CHECK (octet_length(previous_token_hash) = 32),  -- only to answer KEY_REPLACED
  last_revision       bigint NOT NULL DEFAULT 0,     -- one counter for the account, given out under this row's lock
  removal_held_until  timestamptz                    -- set when a device with the key stops a waiting removal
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

-- All records of one request carry the same revision. The app sends one request a day, however much was
-- logged, so revisions show on which days it was opened and nothing more.
CREATE TABLE vault.record (
  user_id    text   NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  id         bytea  NOT NULL CHECK (octet_length(id) = 16),
  revision   bigint NOT NULL,
  key_number int    NOT NULL,
  box        bytea  NOT NULL CHECK (octet_length(box) IN (4096, 16384, 65536)),  -- the format's three sizes
  PRIMARY KEY (user_id, id)
);
CREATE INDEX ON vault.record (user_id, revision);
ALTER TABLE vault.record ALTER COLUMN box SET STORAGE EXTERNAL;  -- locked data doesn't get smaller

-- What a record was before it was replaced: the three newest copies, one for each week before that, and
-- none older than 30 days. A box that was copied in the last 16 hours isn't copied again, so an app stuck
-- in a loop can't push out the good ones.
CREATE TABLE vault.older (
  user_id    text     NOT NULL,
  id         bytea    NOT NULL,
  nth        smallint NOT NULL,       -- 1 is the newest
  week       date     NOT NULL,       -- the Monday of the week in which it was replaced
  key_number int      NOT NULL,
  box        bytea    NOT NULL,
  FOREIGN KEY (user_id, id) REFERENCES vault.record(user_id, id) ON DELETE CASCADE
);
CREATE INDEX older_in_order ON vault.older (user_id, id, nth);
CREATE INDEX ON vault.older (week);
ALTER TABLE vault.older ALTER COLUMN box SET STORAGE EXTERNAL;

-- "Now": the box that is replaced at every change. Its tag is random and not a count, and there is no
-- date beside it, so nothing says when or how often that was.
CREATE TABLE vault.now (
  user_id    text  PRIMARY KEY REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  tag        bytea NOT NULL CHECK (octet_length(tag) = 16),
  key_number int   NOT NULL,
  box        bytea NOT NULL CHECK (octet_length(box) IN (4096, 16384, 65536))
);
ALTER TABLE vault.now ALTER COLUMN box SET STORAGE EXTERNAL;
-- Replaced rows lie in the file until Postgres cleans up. Here that happens soon.
ALTER TABLE vault.now SET (autovacuum_vacuum_scale_factor = 0, autovacuum_vacuum_threshold = 20,
  toast.autovacuum_vacuum_scale_factor = 0, toast.autovacuum_vacuum_threshold = 100);

-- What Now was when the app moved it to the records, which it does once a day. The three newest.
CREATE TABLE vault.now_older (
  user_id    text     NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  nth        smallint NOT NULL,
  week       date     NOT NULL,
  key_number int      NOT NULL,
  box        bytea    NOT NULL
);
CREATE INDEX now_older_in_order ON vault.now_older (user_id, nth);
CREATE INDEX ON vault.now_older (week);
ALTER TABLE vault.now_older ALTER COLUMN box SET STORAGE EXTERNAL;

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
