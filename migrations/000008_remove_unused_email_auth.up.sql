-- Guest-first release removes the unused Authboss email/password + OTP storage.
DROP TABLE IF EXISTS auth_email_otps;
DROP TABLE IF EXISTS auth_users;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_oauth_provider_check;
ALTER TABLE users ADD CONSTRAINT users_oauth_provider_check
    CHECK (oauth_provider IN ('google', 'apple'));
