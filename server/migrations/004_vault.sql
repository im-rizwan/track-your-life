-- Locked records and wrapped keys. The server can check only their size and shape.
--
-- Nothing here may show how often or at what time something was saved. Someone with a stolen copy could
-- otherwise see when a person prays, or which days were quiet. So no time and no date stands beside a
-- present box. Not even the date: the server's day begins at half past five in the morning in India, so
-- it would show who opens the app for Fajr. Older copies have the number of a 28-day line.
-- Before you add a column, read "When something is saved" in ENCRYPTION.md.
CREATE SCHEMA vault;

CREATE TABLE vault.vault (
  user_id             text PRIMARY KEY REFERENCES accounts.account(id) ON DELETE CASCADE,
  vault_id            uuid   NOT NULL UNIQUE,        -- chosen by the app, never changes
  version             int    NOT NULL DEFAULT 1,     -- goes up with every change of the keys
  key_number          int    NOT NULL CHECK (key_number >= 1),
  recovery_wrap       bytea  NOT NULL CHECK (octet_length(recovery_wrap) BETWEEN 61 AND 256),
  previous_wrap       bytea  CHECK (octet_length(previous_wrap) BETWEEN 61 AND 256),  -- the account key before this one, locked with this one. Null after a new key from a browser
  write_token_hash    bytea  NOT NULL CHECK (octet_length(write_token_hash) = 32),
  previous_token_hash bytea  CHECK (octet_length(previous_token_hash) = 32),  -- only to answer KEY_REPLACED
  last_revision       bigint NOT NULL DEFAULT 0,     -- one counter for the account, given out under this row's lock
  line                int    NOT NULL DEFAULT 0,     -- the highest line so far: a day since 1970, divided by 28
  last_next           bytea,                         -- the last change that was put in place, so that asking twice does no harm
  earlier_wraps       jsonb                          -- only after a restore: the way from each key to the one before it
);

-- After a device with the key has stopped something that waited, nothing of that kind may begin without the key
-- until this day. It belongs to the account, so that a new vault doesn't end it.
CREATE TABLE vault.hold (
  user_id text PRIMARY KEY REFERENCES accounts.account(id) ON DELETE CASCADE,
  until   timestamptz NOT NULL
);

-- What waits 14 days: removing a vault or the whole account, or bringing an earlier vault back.
CREATE TABLE vault.removal (
  user_id      text PRIMARY KEY REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('vault','account','put_back')),  -- 'account' replaces 'vault', never the other way
  put_back     int,                                   -- which one comes back: the number of its key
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

-- What a record was before it was replaced, at most four copies: before the last time (1), the one before
-- that as it stood at one request in seven (2), and where a line replaced it (3), for the two highest lines. The line's number is
-- all that says when that was.
CREATE TABLE vault.older (
  user_id    text     NOT NULL,
  id         bytea    NOT NULL,
  kind       smallint NOT NULL CHECK (kind BETWEEN 1 AND 3),
  line       int      NOT NULL,
  key_number int      NOT NULL,
  box        bytea    NOT NULL,
  FOREIGN KEY (user_id, id) REFERENCES vault.record(user_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX older_in_order ON vault.older (user_id, id, line, kind);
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

-- What Now was when the app moved it to the records, by the same rules. And what it was under an older
-- key that a restore had brought back (4).
CREATE TABLE vault.now_older (
  user_id    text     NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  kind       smallint NOT NULL CHECK (kind BETWEEN 1 AND 4),
  line       int      NOT NULL,
  key_number int      NOT NULL,
  box        bytea    NOT NULL
);
CREATE UNIQUE INDEX now_older_in_order ON vault.now_older (user_id, line, kind);
ALTER TABLE vault.now_older ALTER COLUMN box SET STORAGE EXTERNAL;

-- A new key or a new recovery code that is getting ready. Nobody is given anything of it, and it isn't
-- in the nightly copies. For a new key every record comes here first, locked again.
CREATE TABLE vault.next (
  user_id          text  PRIMARY KEY REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  id               bytea NOT NULL CHECK (octet_length(id) = 16),
  version          int   NOT NULL,                  -- the vault's, when this was begun
  key_number       int   NOT NULL,
  recovery_wrap    bytea NOT NULL CHECK (octet_length(recovery_wrap) BETWEEN 61 AND 256),
  previous_wrap    bytea CHECK (octet_length(previous_wrap) BETWEEN 61 AND 256),
  write_token_hash bytea NOT NULL CHECK (octet_length(write_token_hash) = 32),
  sign_out_others  boolean NOT NULL,                 -- was asked for. It has happened already
  begun            date  NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')::date   -- it goes after 7 days
);
CREATE TABLE vault.next_record (
  user_id text  NOT NULL REFERENCES vault.next(user_id) ON DELETE CASCADE,
  id      bytea NOT NULL CHECK (octet_length(id) = 16),
  box     bytea NOT NULL CHECK (octet_length(box) IN (4096, 16384, 65536)),
  PRIMARY KEY (user_id, id)
);
ALTER TABLE vault.next_record ALTER COLUMN box SET STORAGE EXTERNAL;

-- A vault that a new key took the place of, for 7 days. No request gives it out. It is a net under a
-- mistake in the app, and only `backup put-back` brings it back. Not in the nightly copies either: those
-- hold the same.
CREATE TABLE vault.aside (
  user_id          text     NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  since            date     NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')::date,
  key_number       int      NOT NULL,                       -- its key's. At most two: the first of the last 7 days, and the newest
  recovery_wrap    bytea,                                   -- these three are null for records that a restore had brought back
  previous_wrap    bytea,
  write_token_hash bytea,
  PRIMARY KEY (user_id, key_number)
);
CREATE TABLE vault.aside_record (
  user_id    text     NOT NULL,
  vault_key  int      NOT NULL,                             -- of the vault that it was in
  id         bytea,                                         -- null: this was Now
  key_number int      NOT NULL,
  box        bytea    NOT NULL,
  FOREIGN KEY (user_id, vault_key) REFERENCES vault.aside(user_id, key_number) ON DELETE CASCADE
);
CREATE INDEX ON vault.aside_record (user_id, vault_key);
ALTER TABLE vault.aside_record ALTER COLUMN box SET STORAGE EXTERNAL;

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
GRANT SELECT (user_id, due_at), UPDATE (due_at, notified_at) ON vault.removal TO mail_app;
