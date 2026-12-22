-- Locked records and wrapped keys. The server can check only their size and shape.
CREATE SCHEMA vault;

CREATE TABLE vault.vault (
  user_id          text PRIMARY KEY REFERENCES public."User"(id) ON DELETE CASCADE,
  vault_id         uuid    NOT NULL UNIQUE,          -- chosen by the app, never changes
  version          int     NOT NULL DEFAULT 1,       -- goes up with every change to this row by the app
  key_number       int     NOT NULL DEFAULT 1 CHECK (key_number >= 1),
  recovery_wrap    bytea   NOT NULL CHECK (octet_length(recovery_wrap) <= 256),
  id_wrap          bytea   NOT NULL CHECK (octet_length(id_wrap) <= 256),
  previous_wrap    bytea            CHECK (octet_length(previous_wrap) <= 256),
  write_token_hash bytea   NOT NULL CHECK (octet_length(write_token_hash) = 32),
  previous_token_hash bytea         CHECK (octet_length(previous_token_hash) = 32), -- only to answer KEY_REPLACED
  last_revision    bigint  NOT NULL DEFAULT 0,       -- one counter for the account, given out under this row's lock
  used_bytes       bigint  NOT NULL DEFAULT 0,       -- present boxes; at most 100 MB
  older_bytes      bigint  NOT NULL DEFAULT 0,       -- older copies; above 100 MB the oldest go first
  written_on       date,                             -- with written_bytes: at most 300 MB a day, enough to lock
  written_bytes    bigint  NOT NULL DEFAULT 0,       -- a full account again, too little to fill the database
  removal_held_until timestamptz,                    -- set when a device with the key stops a removal that was waiting
  created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE vault.removal (               -- waiting removals of a vault or of the whole account, in one place
  user_id      text PRIMARY KEY REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('vault','account')),   -- 'account' replaces 'vault', never the other way
  requested_at timestamptz NOT NULL DEFAULT now(),
  due_at       timestamptz NOT NULL,
  notified_at  timestamptz                 -- set by Mail when the notice was really handed over
);
CREATE INDEX ON vault.removal (due_at);

CREATE TABLE vault.gone (                  -- remembers that a vault was removed on purpose, and which
  user_id    text NOT NULL REFERENCES public."User"(id) ON DELETE CASCADE,
  vault_id   uuid NOT NULL,
  removed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, vault_id)
);

CREATE TABLE vault.record (
  user_id    text   NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  id         bytea  NOT NULL CHECK (octet_length(id) = 16),
  revision   bigint NOT NULL,
  key_number int    NOT NULL,
  box        bytea  NOT NULL CHECK (octet_length(box) BETWEEN 1 AND 65600),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, id)
);
CREATE UNIQUE INDEX ON vault.record (user_id, revision);
ALTER TABLE vault.record ALTER COLUMN box SET STORAGE EXTERNAL;  -- locked data doesn't compress

CREATE TABLE vault.older (                 -- replaced copies: the 5 newest, and the last of each earlier day, for 30 days
  user_id     text   NOT NULL,
  id          bytea  NOT NULL,
  revision    bigint NOT NULL,
  key_number  int    NOT NULL,
  box         bytea  NOT NULL,
  replaced_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, id, revision),
  FOREIGN KEY (user_id, id) REFERENCES vault.record(user_id, id) ON DELETE CASCADE
);
CREATE INDEX ON vault.older (replaced_at);
ALTER TABLE vault.older ALTER COLUMN box SET STORAGE EXTERNAL;

CREATE TABLE vault.transfer (
  user_id    text  NOT NULL REFERENCES vault.vault(user_id) ON DELETE CASCADE,
  id         bytea NOT NULL CHECK (octet_length(id) = 16),
  box        bytea NOT NULL CHECK (octet_length(box) <= 256),
  expires_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, id)
);
CREATE INDEX ON vault.transfer (expires_at);
GRANT USAGE ON SCHEMA vault TO vault_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA vault TO vault_app;

-- Mail notes when the notice about a waiting removal was really handed over. Nothing is removed before.
GRANT USAGE ON SCHEMA vault TO mail_app;
GRANT SELECT (user_id), UPDATE (notified_at) ON vault.removal TO mail_app;
