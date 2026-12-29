package authflow

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/aarondl/authboss/v3"
	"github.com/aarondl/authboss/v3/lock"

	"github.com/bus-tracker/api/internal/repository/postgres"
)

const (
	otpTemplateHTML = "otp_html"
	otpTemplateText = "otp_txt"
	dataOTP         = "otp"
)

type otpInput struct {
	Email string `json:"email"`
	Code  string `json:"code"`
}

// request emails a code. The response is the same whether or not the account
// exists, is locked or is rate limited.
func (h *flow) requestCode(w http.ResponseWriter, r *http.Request) error {
	in, ok := readOTPInput(w, r)
	if !ok {
		return nil
	}
	if err := h.send(r.Context(), in.Email); err != nil {
		h.ab.RequestLogger(r).Errorf("send otp: %+v", err)
	}
	return writeJSON(w, http.StatusOK, "success", "If that account exists, a code has been sent. Please wait a minute before asking again.")
}

func (h *flow) send(ctx context.Context, email string) error {
	user, err := h.ab.Config.Storage.Server.Load(ctx, email)
	if errors.Is(err, authboss.ErrUserNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if lock.IsLocked(authboss.MustBeLockable(user)) || isBanned(user) {
		return nil
	}
	code, err := h.otps.Issue(ctx, user.GetPID())
	if errors.Is(err, postgres.ErrOTPThrottled) {
		return nil
	}
	if err != nil {
		return err
	}
	return h.ab.Email(ctx, authboss.Email{
		To:      []string{user.GetPID()},
		From:    h.ab.Config.Mail.From,
		Subject: h.ab.Config.Mail.SubjectPrefix + "Your verification code",
	}, authboss.EmailResponseOptions{
		Data:         authboss.NewHTMLData(dataOTP, code),
		HTMLTemplate: otpTemplateHTML,
		TextTemplate: otpTemplateText,
	})
}

// verify checks a code. Success proves ownership of the address, so it confirms
// the account and starts a fresh session.
func (h *flow) verifyCode(w http.ResponseWriter, r *http.Request) error {
	in, ok := readOTPInput(w, r)
	if !ok {
		return nil
	}
	invalid := func() error {
		return writeJSON(w, http.StatusUnauthorized, "failure", "Invalid or expired code.")
	}

	user, err := h.ab.Config.Storage.Server.Load(r.Context(), in.Email)
	if errors.Is(err, authboss.ErrUserNotFound) {
		return invalid()
	}
	if err != nil {
		return err
	}
	if lock.IsLocked(authboss.MustBeLockable(user)) {
		return invalid()
	}
	if err := h.otps.Verify(r.Context(), user.GetPID(), in.Code); errors.Is(err, postgres.ErrOTPInvalid) {
		return invalid()
	} else if err != nil {
		return err
	}

	confirmable := authboss.MustBeConfirmable(user)
	confirmable.PutConfirmed(true)
	confirmable.PutConfirmSelector("")
	confirmable.PutConfirmVerifier("")
	authboss.MustBeLockable(user).PutAttemptCount(0)
	if err := h.ab.Config.Storage.Server.Save(r.Context(), user); err != nil {
		return err
	}

	// The code proved ownership of the address; a ban is reported only now.
	au, ok := user.(*postgres.AuthUser)
	if !ok {
		return errors.New("authflow: unexpected user type")
	}
	if au.IsBanned(time.Now()) {
		return writeError(w, http.StatusForbidden, "BANNED", "Access has been restricted.")
	}
	return h.writeTokens(w, r, au.UserID)
}

func isBanned(user authboss.User) bool {
	u, ok := user.(*postgres.AuthUser)
	return ok && u.IsBanned(time.Now())
}

// readOTPInput insists on a JSON content type, which a cross-site HTML form
// cannot send.
func readOTPInput(w http.ResponseWriter, r *http.Request) (otpInput, bool) {
	var in otpInput
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		_ = writeJSON(w, http.StatusUnsupportedMediaType, "failure", "Content-Type must be application/json.")
		return in, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || strings.TrimSpace(in.Email) == "" {
		_ = writeJSON(w, http.StatusBadRequest, "failure", "A JSON body with an email is required.")
		return in, false
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Code = strings.TrimSpace(in.Code)
	return in, true
}

func writeJSON(w http.ResponseWriter, code int, status, message string) error {
	return writeBody(w, code, map[string]string{"status": status, "message": message})
}

// codeRenderer adds the sign-up code to Authboss's confirmation email.
type codeRenderer struct{ authboss.Renderer }

func (c codeRenderer) Render(ctx context.Context, page string, data authboss.HTMLData) ([]byte, string, error) {
	if u, ok := ctx.Value(authboss.CTXKeyUser).(*postgres.AuthUser); ok && u.SignupOTP != "" {
		data = data.MergeKV(dataOTP, u.SignupOTP)
	}
	return c.Renderer.Render(ctx, page, data)
}

// issueSignupCode runs after registration, before Authboss sends its email.
func (h *flow) issueSignupCode(_ http.ResponseWriter, r *http.Request, _ bool) (bool, error) {
	if u, ok := r.Context().Value(authboss.CTXKeyUser).(*postgres.AuthUser); ok {
		code, err := h.otps.Issue(r.Context(), u.Email)
		if err != nil {
			// The link in the same email still works, so do not fail sign-up.
			h.ab.RequestLogger(r).Errorf("issue sign-up otp: %+v", err)
			return false, nil
		}
		u.SignupOTP = code
	}
	return false, nil
}
