-- The lists themselves are a file in the code, the same for everyone, changed by a release.
CREATE SCHEMA catalogue;
CREATE TABLE catalogue.app_info (
  one            boolean PRIMARY KEY DEFAULT true CHECK (one),
  oldest_ios     text NOT NULL,
  oldest_android text NOT NULL,
  oldest_web     text NOT NULL
);
INSERT INTO catalogue.app_info (oldest_ios, oldest_android, oldest_web) VALUES ('0.0.0', '0.0.0', '0.0.0');
CREATE TABLE catalogue.notice (
  id          text PRIMARY KEY,
  body        text NOT NULL,
  shown_from  timestamptz NOT NULL DEFAULT now(),
  shown_until timestamptz
);
GRANT USAGE ON SCHEMA catalogue TO catalogue_app;
GRANT SELECT ON ALL TABLES IN SCHEMA catalogue TO catalogue_app;
