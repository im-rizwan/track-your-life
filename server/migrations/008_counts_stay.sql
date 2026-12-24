-- Wrong passwords, and the limits on codes, emails and sign-ups. Until now these two tables were UNLOGGED: quicker, but
-- Neon forgets such a table whenever the database goes to sleep, which is after five quiet minutes. Somebody could wait
-- that long, and guess again. Now they are kept like all others.
ALTER TABLE accounts.failed_sign_in SET LOGGED;
ALTER TABLE platform.rate_limit SET LOGGED;
