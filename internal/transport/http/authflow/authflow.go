// Package authflow runs email/password registration, confirmation, recovery and
// lockout (Authboss) plus email OTP, and hands successful logins to the API's
// JWT + refresh token issuer. It sets no cookies.
package authflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/aarondl/authboss/v3"
	_ "github.com/aarondl/authboss/v3/auth"
	_ "github.com/aarondl/authboss/v3/confirm"
	"github.com/aarondl/authboss/v3/defaults"
	_ "github.com/aarondl/authboss/v3/lock"
	_ "github.com/aarondl/authboss/v3/recover"
	_ "github.com/aarondl/authboss/v3/register"
	"github.com/google/uuid"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/repository/postgres"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/dto"
)

const mount = "/v1/auth"

// Tokens is implemented by *service.AuthService.
type Tokens interface {
	LoginUser(ctx context.Context, userID uuid.UUID) (service.TokenPair, error)
	RevokeUserSessions(ctx context.Context, userID uuid.UUID) error
}

type OTPStore interface {
	Issue(ctx context.Context, email string) (string, error)
	Verify(ctx context.Context, email, code string) error
}

type Dependencies struct {
	Store    authboss.ServerStorer
	OTPs     OTPStore
	Tokens   Tokens
	Mailer   authboss.Mailer
	Renderer authboss.Renderer
	RootURL  string
	From     string
}

type flow struct {
	ab     *authboss.Authboss
	otps   OTPStore
	tokens Tokens
}

// New returns the handler for the routes below /v1/auth.
func New(deps Dependencies) (http.Handler, error) {
	if deps.Store == nil || deps.OTPs == nil || deps.Tokens == nil || deps.Mailer == nil || deps.Renderer == nil {
		return nil, fmt.Errorf("authflow dependencies must not be nil")
	}
	ab := authboss.New()
	ab.Config.Paths.Mount = mount
	ab.Config.Paths.RootURL = deps.RootURL
	ab.Config.Mail.From = deps.From
	ab.Config.Mail.SubjectPrefix = "[Bus Tracker] "
	ab.Config.Storage.Server = deps.Store
	ab.Config.Storage.SessionState = noState{}
	ab.Config.Core.ViewRenderer = defaults.JSONRenderer{}
	ab.Config.Core.MailRenderer = codeRenderer{deps.Renderer}
	defaults.SetCore(&ab.Config, true, false)
	ab.Config.Core.BodyReader = newBodyReader(ab.Config.Core.BodyReader)
	// Set this after SetCore: SetCore installs a development LogMailer.
	ab.Config.Core.Mailer = deps.Mailer
	ab.Config.Modules.MailNoGoroutine = true
	ab.Config.Modules.RegisterPreserveFields = []string{"email"}

	f := &flow{ab: ab, otps: deps.OTPs, tokens: deps.Tokens}
	// Registered before Init so it runs before the confirm module sends mail.
	ab.Events.After(authboss.EventRegister, f.issueSignupCode)
	if err := ab.Init(); err != nil {
		return nil, fmt.Errorf("initialize Authboss: %w", err)
	}
	// Registered after Init so the lock and confirm checks run first.
	ab.Events.Before(authboss.EventAuth, f.rejectBanned)
	ab.Events.After(authboss.EventAuth, f.respondWithTokens)
	ab.Events.After(authboss.EventRecoverEnd, f.revokeAfterReset)

	if err := ab.Config.Core.MailRenderer.Load(otpTemplateHTML, otpTemplateText); err != nil {
		return nil, fmt.Errorf("load OTP templates: %w", err)
	}
	ab.Config.Core.Router.Post("/otp/request", ab.Config.Core.ErrorHandler.Wrap(f.requestCode))
	ab.Config.Core.Router.Post("/otp/verify", ab.Config.Core.ErrorHandler.Wrap(f.verifyCode))

	return ab.LoadClientStateMiddleware(http.StripPrefix(mount, ab.Config.Core.Router)), nil
}

// rejectBanned runs only after the password matched, so it does not reveal ban
// state to someone who does not know the password.
func (f *flow) rejectBanned(w http.ResponseWriter, r *http.Request, handled bool) (bool, error) {
	if handled {
		return false, nil // locked or unconfirmed: already answered
	}
	u, ok := r.Context().Value(authboss.CTXKeyUser).(*postgres.AuthUser)
	if !ok {
		return false, fmt.Errorf("authflow: no user in login context")
	}
	if u.IsBanned(time.Now()) {
		return true, writeError(w, http.StatusForbidden, "BANNED", "Access has been restricted.")
	}
	return false, nil
}

func (f *flow) respondWithTokens(w http.ResponseWriter, r *http.Request, handled bool) (bool, error) {
	if handled {
		return false, nil
	}
	u, ok := r.Context().Value(authboss.CTXKeyUser).(*postgres.AuthUser)
	if !ok {
		return false, fmt.Errorf("authflow: no user in login context")
	}
	return true, f.writeTokens(w, r, u.UserID)
}

func (f *flow) writeTokens(w http.ResponseWriter, r *http.Request, userID uuid.UUID) error {
	pair, err := f.tokens.LoginUser(r.Context(), userID)
	if errors.Is(err, domain.ErrBanned) {
		return writeError(w, http.StatusForbidden, "BANNED", "Access has been restricted.")
	}
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	return writeBody(w, http.StatusOK, dto.AuthTokenResponse{
		UserID:       &pair.SubjectID,
		Role:         string(pair.Role),
		Attested:     pair.Attested,
		AccessToken:  pair.AccessToken,
		ExpiresIn:    pair.ExpiresInSec,
		RefreshToken: pair.RefreshToken,
	})
}

// revokeAfterReset signs the user out everywhere once the password has changed.
func (f *flow) revokeAfterReset(_ http.ResponseWriter, r *http.Request, _ bool) (bool, error) {
	u, ok := r.Context().Value(authboss.CTXKeyUser).(*postgres.AuthUser)
	if !ok {
		return false, fmt.Errorf("authflow: no user in recovery context")
	}
	return false, f.tokens.RevokeUserSessions(r.Context(), u.UserID)
}

func writeError(w http.ResponseWriter, status int, code, message string) error {
	return writeBody(w, status, dto.ErrorResponse{Error: dto.ErrorBody{Code: code, Message: message}})
}

func writeBody(w http.ResponseWriter, status int, body any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(body)
}

// noState satisfies Authboss's session interface without storing anything:
// sessions are the JWT and refresh token.
type noState struct{}

func (noState) ReadState(*http.Request) (authboss.ClientState, error) { return nil, nil }

func (noState) WriteState(http.ResponseWriter, authboss.ClientState, []authboss.ClientStateEvent) error {
	return nil
}
