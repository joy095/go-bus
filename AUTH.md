# Sign-in: email/password + email OTP

Replaces Google/Apple OAuth. Anonymous device registration is unchanged.
Accounts live in Postgres (`auth_users`); logins return the same access JWT and
refresh token as before. No cookies.

## Install

```sh
go get github.com/aarondl/authboss/v3@v3.5.3 github.com/wneessen/go-mail@v0.6.2
go mod tidy
# apply migrations/000006_email_otp_auth.up.sql (docker compose "migrate" does it)
go test ./...
# end-to-end auth tests need a migrated scratch database:
TEST_DATABASE_URL='postgres://...' go test ./internal/transport/http/authflow
```

No `go.mod` yet? Run `go mod init github.com/bus-tracker/api` first.

## Environment

| Variable | Default | Notes |
|---|---|---|
| `AUTH_ROOT_URL` | `http://localhost:8080` | Used in emailed links. Must be https in production. |
| `SMTP_HOST` | empty | Required in production. Empty = emails are written to the log. |
| `SMTP_PORT` | `587` | TLS is mandatory. |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | empty | Required with `SMTP_HOST`. |
| `SMTP_FROM` | `no-reply@example.com` | |

`GOOGLE_OAUTH_CLIENT_ID` and `APPLE_OAUTH_CLIENT_ID` are no longer read.

## Client notes

- A login succeeded only if the response has `access_token`. A wrong password
  returns HTTP 200, and unconfirmed or locked accounts return 307, both with
  `"status":"failure"`.
- Codes last 10 minutes, allow 5 attempts, and can be resent after 60 s (5 per hour).
- 3 wrong passwords in a short window lock the account (Authboss defaults).

## Bans

| banned | banned_until | Meaning |
|---|---|---|
| 0 | any | Not banned |
| 1 | 0 | Permanent |
| 1 | future | Temporary |
| 1 | past | Expired, allowed |

`banned_until` is Unix **seconds** (`INTEGER`, so it ends in January 2038).

```sql
UPDATE auth_users SET banned = 1,
  banned_until = EXTRACT(EPOCH FROM NOW() + INTERVAL '7 days')::int
WHERE email = 'rider@example.com';
```

`POST /v1/admin/users/:id/ban` and `DELETE` on the same path set these columns too.
A ban blocks login, OTP, refresh and catalog writes. An access token already
issued stays valid until it expires (15 min by default) on other endpoints.
Banned users cannot delete their account, which would free the email again.

## Known limitations

- Old Google/Apple accounts have no stored email, so they are not linked to new
  accounts. Their routes and roles stay on the old user ID.
- Someone can register another person's address with their own password. If the
  owner later verifies by code, that password still works until it is reset.
