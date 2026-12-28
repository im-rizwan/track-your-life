-- Which version of the Terms and the Privacy Policy somebody agreed to when they signed up: the day on both pages, such as
-- 2027-01-15. When they did is created_at. Their box also says that they are 18 or over, so no age is kept here.
-- Empty for whoever signed up before the pages were there.
--
-- IF NOT EXISTS, because bringing back a copy from before this adds the first one itself (internal/backup/join.go).
ALTER TABLE accounts.account ADD COLUMN IF NOT EXISTS agreed text;
ALTER TABLE accounts.newcomer ADD COLUMN IF NOT EXISTS agreed text;
