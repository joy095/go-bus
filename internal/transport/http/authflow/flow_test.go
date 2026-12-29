package authflow_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aarondl/authboss/v3"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/bus-tracker/api/internal/platform/email"
	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/ratelimit"
	"github.com/bus-tracker/api/internal/repository/postgres"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/authflow"
	"github.com/bus-tracker/api/internal/transport/http/handler"
	"github.com/bus-tracker/api/internal/transport/http/router"
)

// Needs a migrated database: TEST_DATABASE_URL=postgres://... go test ./...

type outbox struct{ sent []authboss.Email }

func (o *outbox) Send(_ context.Context, m authboss.Email) error {
	o.sent = append(o.sent, m)
	return nil
}

type app struct {
	t     *testing.T
	h     http.Handler
	mail  *outbox
	db    *pgxpool.Pool
	otps  *postgres.OTPStore
	admin *postgres.AdminRepo
	clock time.Time
	email string
	ip    int
}

func newApp(t *testing.T) *app {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	a := &app{t: t, mail: &outbox{}, db: db, clock: time.Now(), email: uuid.NewString() + "@example.com"}
	a.otps = postgres.NewOTPStore(db)
	a.otps.Now = func() time.Time { return a.clock }
	a.admin = postgres.NewAdminRepo(db)
	cfg := config.Config{AppEnv: "development", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 18}}
	jwt := auth.NewJWTManager("0123456789012345678901234567890123", "test", time.Minute)
	svc := service.NewAuthService(config.AuthConfig{RefreshTokenTTL: time.Hour},
		postgres.NewDeviceRepo(db), postgres.NewUserRepo(db), a.admin, jwt, nil, nil)
	flow, err := authflow.New(authflow.Dependencies{
		Store: postgres.NewAuthbossStore(db), OTPs: a.otps, Tokens: svc, Mailer: a.mail,
		Renderer: email.NewEmailRenderer(), RootURL: "http://example.test", From: "no-reply@example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	a.h, err = router.New(cfg, jwt, ratelimit.NewMemoryLimiter(nil), metrics.New(reg), reg,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		router.Handlers{Health: &handler.HealthHandler{}, Auth: handler.NewAuthHandler(svc), Catalog: &handler.CatalogHandler{},
			VoteLocation: &handler.VoteLocationHandler{}, Admin: &handler.AdminHandler{}, WS: &handler.WSHandler{}, AuthFlow: flow})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

type reply struct {
	Code int
	Body map[string]any
	Raw  string
}

func (a *app) do(method, path string, body map[string]string, bearer string) reply {
	a.t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	a.ip++ // a new client address each time keeps the rate limiter out of the way
	req.RemoteAddr = "10.0." + string(rune('0'+a.ip%10)) + "." + string(rune('0'+a.ip/10%10)) + ":1"
	rr := httptest.NewRecorder()
	a.h.ServeHTTP(rr, req)
	out := reply{Code: rr.Code, Raw: rr.Body.String()}
	_ = json.Unmarshal(rr.Body.Bytes(), &out.Body)
	if len(rr.Result().Cookies()) != 0 {
		a.t.Fatalf("%s set a cookie", path)
	}
	return out
}

func (a *app) creds(pw string) map[string]string {
	return map[string]string{"email": a.email, "password": pw, "confirm_password": pw}
}

const pass = "StrongPass!2026"

var codeRE = regexp.MustCompile(`code is: (\d{6})`)

func (a *app) lastCode() string {
	return codeRE.FindStringSubmatch(a.mail.sent[len(a.mail.sent)-1].TextBody)[1]
}

func (a *app) login(pw string) reply { return a.do("POST", "/v1/auth/login", a.creds(pw), "") }

func (a *app) refresh(tok string) reply {
	return a.do("POST", "/v1/auth/refresh", map[string]string{"refresh_token": tok}, "")
}

func (a *app) verify(code string) reply {
	return a.do("POST", "/v1/auth/otp/verify", map[string]string{"email": a.email, "code": code}, "")
}

func (a *app) signUp() reply {
	a.t.Helper()
	a.do("POST", "/v1/auth/register", a.creds(pass), "")
	if len(a.mail.sent) != 1 {
		a.t.Fatalf("sent %d emails, want 1", len(a.mail.sent))
	}
	r := a.verify(a.lastCode())
	if r.Code != 200 || r.Body["access_token"] == nil {
		a.t.Fatalf("verify = %d %s", r.Code, r.Raw)
	}
	return r
}

func (a *app) setBan(banned int, until int64) {
	a.t.Helper()
	if _, err := a.db.Exec(context.Background(), `UPDATE auth_users SET banned=$2, banned_until=$3 WHERE email=$1`, a.email, banned, until); err != nil {
		a.t.Fatal(err)
	}
}

func TestSignUpLoginRefreshLogout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := newApp(t)
	a.do("POST", "/v1/auth/register", a.creds(pass), "")
	if r := a.login(pass); r.Body["access_token"] != nil {
		t.Fatalf("unconfirmed login got tokens: %d %s", r.Code, r.Raw)
	} else {
		t.Logf("unconfirmed: %d %s", r.Code, r.Raw)
	}
	if r := a.verify(a.lastCode()); r.Code != 200 {
		t.Fatalf("verify = %d %s", r.Code, r.Raw)
	}
	r := a.login(pass)
	if r.Code != 200 || r.Body["access_token"] == nil || r.Body["role"] != "verified_user" {
		t.Fatalf("login = %d %s", r.Code, r.Raw)
	}
	if w := a.login("WrongPass!2026"); w.Body["access_token"] != nil {
		t.Fatal("wrong password got tokens")
	} else {
		t.Logf("wrong password: %d %s", w.Code, w.Raw)
	}
	next := a.refresh(r.Body["refresh_token"].(string))
	if next.Code != 200 {
		t.Fatalf("refresh = %d %s", next.Code, next.Raw)
	}
	tok := next.Body["refresh_token"].(string)
	if r := a.do("POST", "/v1/auth/logout", map[string]string{"refresh_token": tok}, ""); r.Code != 204 {
		t.Fatalf("logout = %d %s", r.Code, r.Raw)
	}
	if r := a.refresh(tok); r.Code != 401 {
		t.Fatalf("refresh after logout = %d %s", r.Code, r.Raw)
	}
	before := len(a.mail.sent)
	a.do("POST", "/v1/auth/register", a.creds(pass), "")
	var users int
	_ = a.db.QueryRow(context.Background(), `SELECT count(*) FROM auth_users WHERE email=$1`, a.email).Scan(&users)
	if users != 1 || len(a.mail.sent) != before {
		t.Fatal("duplicate registration had an effect")
	}
}

func TestConfirmLinkAndPasswordReset(t *testing.T) {
	a := newApp(t)
	a.do("POST", "/v1/auth/register", a.creds(pass), "")
	link := regexp.MustCompile(`http://\S+`).FindString(a.mail.sent[0].TextBody)
	u, _ := url.Parse(link)
	a.do("GET", u.RequestURI(), nil, "")
	r := a.login(pass)
	if r.Code != 200 || r.Body["access_token"] == nil {
		t.Fatalf("login after link %q = %d %s", link, r.Code, r.Raw)
	}
	a.do("POST", "/v1/auth/recover", map[string]string{"email": a.email}, "")
	link = regexp.MustCompile(`http://\S+`).FindString(a.mail.sent[len(a.mail.sent)-1].TextBody)
	u, _ = url.Parse(link)
	const newPass = "NewStrongPass!2026"
	reset := a.do("POST", "/v1/auth/recover/end", map[string]string{"token": u.Query().Get("token"), "password": newPass, "confirm_password": newPass}, "")
	if x := a.login(newPass); x.Body["access_token"] == nil {
		t.Fatalf("new password: reset=%d %s login=%s", reset.Code, reset.Raw, x.Raw)
	}
	if x := a.refresh(r.Body["refresh_token"].(string)); x.Code == 200 {
		t.Fatal("old session survived password reset")
	}
}

func TestBanTable(t *testing.T) {
	a := newApp(t)
	a.signUp()
	now := time.Now().Unix()
	for _, c := range []struct {
		name    string
		banned  int
		until   int64
		allowed bool
	}{
		{"not banned", 0, 0, true},
		{"not banned, stale time", 0, now + 3600, true},
		{"permanent", 1, 0, false},
		{"temporary", 1, now + 3600, false},
		{"expired", 1, now - 1, true},
	} {
		a.setBan(0, 0)
		session := a.login(pass).Body["refresh_token"].(string)
		a.setBan(c.banned, c.until)
		a.clock = a.clock.Add(2 * time.Hour) // clear the code send limits
		a.do("POST", "/v1/auth/otp/request", map[string]string{"email": a.email}, "")
		mails := len(a.mail.sent)
		got := a.login(pass)
		if (got.Body["access_token"] != nil) != c.allowed || (!c.allowed && got.Code != 403) {
			t.Fatalf("%s: login = %d %s", c.name, got.Code, got.Raw)
		}
		if ref := a.refresh(session); (ref.Code == 200) != c.allowed {
			t.Fatalf("%s: refresh = %d %s", c.name, ref.Code, ref.Raw)
		}
		a.clock = a.clock.Add(2 * time.Hour)
		a.do("POST", "/v1/auth/otp/request", map[string]string{"email": a.email}, "")
		if sent := len(a.mail.sent) > mails; sent != c.allowed {
			t.Fatalf("%s: code sent = %v", c.name, sent)
		}
	}
	// A code issued before the ban must not work after it.
	a.setBan(0, 0)
	a.clock = a.clock.Add(2 * time.Hour)
	a.do("POST", "/v1/auth/otp/request", map[string]string{"email": a.email}, "")
	code := a.lastCode()
	a.setBan(1, 0)
	if r := a.verify(code); r.Code != 403 {
		t.Fatalf("verify while banned = %d %s", r.Code, r.Raw)
	}
}

func TestAdminBanUnbanAndDelete(t *testing.T) {
	a := newApp(t)
	first := a.signUp()
	ctx := context.Background()
	id := uuid.MustParse(first.Body["user_id"].(string))
	until := time.Now().Add(time.Hour)
	if _, err := a.admin.CreateBan(ctx, ban(id, &until), nil); err != nil {
		t.Fatal(err)
	}
	var banned int
	var bu int64
	_ = a.db.QueryRow(ctx, `SELECT banned, banned_until FROM auth_users WHERE user_id=$1`, id).Scan(&banned, &bu)
	if banned != 1 || bu != until.Unix() {
		t.Fatalf("admin ban wrote %d %d", banned, bu)
	}
	access := first.Body["access_token"].(string)
	if r := a.do("DELETE", "/v1/me", nil, access); r.Code != 403 {
		t.Fatalf("banned user delete = %d %s", r.Code, r.Raw)
	}
	if err := a.admin.RevokeBan(ctx, "user", id, audit(id)); err != nil {
		t.Fatal(err)
	}
	if r := a.login(pass); r.Code != 200 {
		t.Fatalf("login after unban = %d %s", r.Code, r.Raw)
	}
	if r := a.do("DELETE", "/v1/me", nil, access); r.Code != 204 {
		t.Fatalf("delete = %d %s", r.Code, r.Raw)
	}
	if r := a.login(pass); r.Body["access_token"] != nil {
		t.Fatal("deleted user can still log in")
	}
	a.do("POST", "/v1/auth/register", a.creds(pass), "")
	var n int
	_ = a.db.QueryRow(ctx, `SELECT count(*) FROM auth_users WHERE email=$1`, a.email).Scan(&n)
	if n != 1 {
		t.Fatal("could not register again after delete")
	}
}

func ban(id uuid.UUID, until *time.Time) user.Ban {
	return user.Ban{TargetType: "user", TargetID: id, Reason: "test ban", ExpiresAt: until}
}

func audit(id uuid.UUID) user.AuditLog {
	return user.AuditLog{ActorUserID: id, Action: "unban_user", TargetType: "user", TargetID: id}
}
