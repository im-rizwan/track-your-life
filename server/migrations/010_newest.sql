-- The server looks at its start whether all of these files have run, and stops if one is missing (internal/app/app.go).
-- Without 009, for one, it said that it was fine while every sign-up failed.
GRANT SELECT ON platform.migration TO platform_app;
