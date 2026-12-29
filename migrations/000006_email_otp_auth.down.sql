DROP TABLE IF EXISTS auth_email_otps;
DROP TABLE IF EXISTS auth_users;
-- users rows with oauth_provider = 'email' may own routes/stops/buses, so they
-- are kept and the widened CHECK constraint stays in place.
