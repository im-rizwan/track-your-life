-- People who are signing up and haven't confirmed their address. Anyone can sign up with anyone's address, and
-- nobody may find out in that way who has an account here. So a sign-up is written down in the same way whether the
-- address has an account or not, and the account itself is only made when the code from the email comes back.
CREATE TABLE accounts.newcomer (
  id           text PRIMARY KEY,
  address_hash bytea NOT NULL CHECK (octet_length(address_hash) = 32),       -- keyed. The address itself isn't kept
  number_hash  bytea NOT NULL UNIQUE CHECK (octet_length(number_hash) = 32), -- of the number that only the one who began knows
  password     text NOT NULL,                 -- Argon2id. It goes on the account, and no other sign-up's does
  code_hash    text NOT NULL,                 -- keyed
  code_until   timestamptz NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON accounts.newcomer (address_hash, created_at);
CREATE INDEX ON accounts.newcomer (created_at);
GRANT SELECT, INSERT, UPDATE, DELETE ON accounts.newcomer TO accounts_app;
GRANT SELECT ON accounts.newcomer TO copies_app;

-- Before this, a sign-up was an account that wasn't confirmed. Whoever is in the middle of one signs up again.
-- accounts.sign_up isn't used any more. It stays for now, so that the server's version before this one still runs.
DELETE FROM accounts.account WHERE NOT email_verified;
