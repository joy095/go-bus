package email

import (
	"context"
	"fmt"
	"log"

	"github.com/aarondl/authboss/v3"
	gomail "github.com/wneessen/go-mail"
)

type Mailer struct {
	client *gomail.Client
	from   string
}

func NewMailer(host string, port int, username, password, from string) (*Mailer, error) {
	if host == "" {
		return nil, fmt.Errorf("SMTP host is empty")
	}
	client, err := gomail.NewClient(host,
		gomail.WithPort(port),
		gomail.WithTLSPolicy(gomail.TLSMandatory),
		gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover),
		gomail.WithUsername(username),
		gomail.WithPassword(password),
	)
	if err != nil {
		return nil, fmt.Errorf("create SMTP client: %w", err)
	}
	return &Mailer{client: client, from: from}, nil
}

func (m *Mailer) Send(_ context.Context, message authboss.Email) error {
	if len(message.To) == 0 {
		return fmt.Errorf("email recipient is missing")
	}
	msg := gomail.NewMsg()
	from := message.From
	if from == "" {
		from = m.from
	}
	if err := msg.From(from); err != nil {
		return fmt.Errorf("set email sender: %w", err)
	}
	if err := msg.To(message.To...); err != nil {
		return fmt.Errorf("set email recipient: %w", err)
	}
	msg.Subject(message.Subject)
	if message.TextBody != "" {
		msg.SetBodyString(gomail.TypeTextPlain, message.TextBody)
	}
	// SetBodyString replaces the body, so HTML is added as an alternative to
	// keep the plain-text part.
	if message.HTMLBody != "" {
		if message.TextBody != "" {
			msg.AddAlternativeString(gomail.TypeTextHTML, message.HTMLBody)
		} else {
			msg.SetBodyString(gomail.TypeTextHTML, message.HTMLBody)
		}
	}
	if message.TextBody == "" && message.HTMLBody == "" {
		return fmt.Errorf("email has no body")
	}
	if err := m.client.DialAndSend(msg); err != nil {
		return fmt.Errorf("send email: %w", err)
	}
	return nil
}

func (m *Mailer) Close() error { return m.client.Close() }

// DevMailer is intentionally only for local development. It never sends mail.
type DevMailer struct{}

func (DevMailer) Send(_ context.Context, message authboss.Email) error {
	log.Printf("[DEV EMAIL] to=%v subject=%q text=%s html=%s", message.To, message.Subject, message.TextBody, message.HTMLBody)
	return nil
}

var _ authboss.Mailer = (*Mailer)(nil)
var _ authboss.Mailer = DevMailer{}
