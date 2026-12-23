-- Who somebody is: an email, a password's hash and signed-in devices. Nothing about the person beyond
-- that: name, age and place are entries like any other, and lie locked in the vault.
CREATE SCHEMA accounts;

CREATE TABLE accounts.account (
  id              text PRIMARY KEY,
  email           text NOT NULL UNIQUE,         -- in small letters
  email_verified  boolean NOT NULL DEFAULT false,
  password        text NOT NULL,                -- Argon2id, with its own salt and settings
  token_version   int NOT NULL DEFAULT 0,       -- goes up to make every access token useless at once
  active          boolean NOT NULL DEFAULT true,
  last_sign_in_at timestamptz,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now()
);

-- One row for each signed-in device. The refresh token itself is only on the device.
CREATE TABLE accounts.session (
  id           text PRIMARY KEY,
  user_id      text NOT NULL REFERENCES accounts.account(id) ON DELETE CASCADE,
  token_hash   bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
  expires_at   timestamptz NOT NULL,            -- always a midnight: the exact time would show when the app was last used
  user_agent   text,                            -- which device it is, for the person's list of devices
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_used_on date NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')::date,  -- a date for the same reason
  password_until timestamptz                    -- the password was typed on this device: good for five minutes
);
CREATE INDEX ON accounts.session (user_id);
CREATE INDEX ON accounts.session (expires_at);

-- Sign-ups that nobody has confirmed yet. Anyone can sign up with anyone's address, also twice at once. So
-- each has a random number that only the one who began it knows, and a password of its own. The code from the
-- email counts only together with that number, and only that password goes on the account.
CREATE TABLE accounts.sign_up (
  number_hash bytea PRIMARY KEY CHECK (octet_length(number_hash) = 32),
  user_id     text NOT NULL REFERENCES accounts.account(id) ON DELETE CASCADE,
  password    text NOT NULL,                    -- Argon2id
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON accounts.sign_up (user_id, created_at);

-- Codes sent by email.
CREATE TABLE accounts.code (
  id         text PRIMARY KEY,
  user_id    text NOT NULL REFERENCES accounts.account(id) ON DELETE CASCADE,
  purpose    text NOT NULL CHECK (purpose IN ('EMAIL_VERIFICATION','PASSWORD_RESET','ACCOUNT_DELETION','EMAIL_CHANGE')),
  code_hash  text NOT NULL,                     -- keyed: without the server's secret it can't be tried out
  new_email  text,                              -- when it is for changing the address
  sign_up    bytea REFERENCES accounts.sign_up(number_hash) ON UPDATE CASCADE ON DELETE CASCADE,  -- when it confirms a sign-up
  expires_at timestamptz NOT NULL,
  used_at    timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON accounts.code (user_id, purpose, created_at);
CREATE INDEX ON accounts.code (expires_at);

-- Wrong passwords of the last minutes. UNLOGGED: quicker, and may be lost in a crash.
-- who is the account's id, or for an email without an account a keyed hash of it, so that both are
-- answered in exactly the same way.
CREATE UNLOGGED TABLE accounts.failed_sign_in (
  who          text NOT NULL,
  attempted_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON accounts.failed_sign_in (who, attempted_at);
CREATE INDEX ON accounts.failed_sign_in (attempted_at);

-- A change of address that was asked for without the vault's key. It waits, like a removal, and a
-- device with the key can stop it. Otherwise whoever gets into the mailbox could keep the account.
CREATE TABLE accounts.email_change (
  user_id      text PRIMARY KEY REFERENCES accounts.account(id) ON DELETE CASCADE,
  new_email    text NOT NULL,
  requested_at timestamptz NOT NULL DEFAULT now(),
  due_at       timestamptz NOT NULL,
  notified_at  timestamptz                      -- set by Mail when the notice was really handed over
);
CREATE INDEX ON accounts.email_change (due_at);

-- What the vault may ask and do about it, for a device that holds the key.
CREATE FUNCTION accounts.email_change_due(who text) RETURNS timestamptz
  LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
  AS $$ SELECT due_at FROM accounts.email_change WHERE user_id = who $$;
CREATE FUNCTION accounts.stop_email_change(who text) RETURNS boolean
  LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
  AS $$ WITH stopped AS (DELETE FROM accounts.email_change WHERE user_id = who RETURNING 1) SELECT EXISTS (SELECT 1 FROM stopped) $$;
REVOKE ALL ON FUNCTION accounts.email_change_due(text), accounts.stop_email_change(text) FROM PUBLIC;

-- With a new key, the person's other devices may be signed out in the same step.
CREATE FUNCTION accounts.sign_out_others(who text, this_session text) RETURNS void
  LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
  AS $$ DELETE FROM accounts.session WHERE user_id = who AND id <> this_session $$;
REVOKE ALL ON FUNCTION accounts.sign_out_others(text, text) FROM PUBLIC;

-- In its first week an account gets less room, see internal/vault/vault.go.
CREATE FUNCTION accounts.is_new(who text) RETURNS boolean
  LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
  AS $$ SELECT created_at > now() - interval '7 days' FROM accounts.account WHERE id = who $$;
REVOKE ALL ON FUNCTION accounts.is_new(text) FROM PUBLIC;

-- The one way to delete a person. In one step it also leaves the goodbye notice and the journal row.
-- The vault's job uses it too, for deletions that had to wait, and has no other right here.
CREATE FUNCTION accounts.delete_user(gone text) RETURNS boolean
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE address text;
BEGIN
  DELETE FROM accounts.account WHERE id = gone RETURNING email INTO address;
  IF address IS NULL THEN
    RETURN false;
  END IF;
  DELETE FROM accounts.failed_sign_in WHERE who = gone;
  INSERT INTO mail.outbox (to_address, kind) VALUES (address, 'account_deleted');
  -- The earlier rows hold an email or a password's hash, and a restore needs only this last one.
  DELETE FROM platform.journal WHERE user_id = gone;
  INSERT INTO platform.journal (user_id, kind) VALUES (gone, 'account_deleted');
  RETURN true;
END $$;
REVOKE ALL ON FUNCTION accounts.delete_user(text) FROM PUBLIC;

GRANT USAGE ON SCHEMA accounts TO accounts_app, vault_app, mail_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON accounts.account, accounts.session, accounts.sign_up, accounts.code, accounts.failed_sign_in, accounts.email_change TO accounts_app;
GRANT EXECUTE ON FUNCTION accounts.delete_user(text) TO accounts_app, vault_app;
GRANT EXECUTE ON FUNCTION accounts.email_change_due(text), accounts.stop_email_change(text), accounts.sign_out_others(text, text), accounts.is_new(text) TO vault_app;
GRANT SELECT (id, email) ON accounts.account TO mail_app;
GRANT SELECT (user_id, due_at), UPDATE (due_at, notified_at) ON accounts.email_change TO mail_app;
