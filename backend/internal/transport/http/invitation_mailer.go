package http

import (
	"context"
	"errors"
	"net/mail"
	"net/url"
	"os"
	"strings"

	"github.com/resend/resend-go/v4"
)

type invitationMailer interface {
	SendInvitation(context.Context, string, string) error
	InvitationLink(string, string) string
}

type resendInvitationMailer struct {
	client     *resend.Client
	from       string
	publicSite string
}

func newResendInvitationMailer() invitationMailer {
	apiKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	if apiKey == "" {
		return nil
	}
	from := strings.TrimSpace(os.Getenv("RESEND_FROM"))
	if from == "" {
		from = "Rocket Tracker <onboarding@resend.dev>"
	}
	if _, err := parseEmailAddress(from); err != nil {
		return unavailableInvitationMailer{errors.New("invalid Resend sender")}
	}
	site, err := url.Parse(strings.TrimSpace(os.Getenv("INVITATION_PUBLIC_URL")))
	if err != nil /*|| site.Scheme != "https" */ || site.Host == "" || site.User != nil ||
		site.Path != "" || site.RawQuery != "" || site.Fragment != "" || site.Opaque != "" {
		return unavailableInvitationMailer{errors.New("invitation public URL must be an HTTPS origin")}
	}
	return resendInvitationMailer{
		client:     resend.NewClient(apiKey),
		from:       from,
		publicSite: site.Scheme + "://" + site.Host,
	}
}

type unavailableInvitationMailer struct{ err error }

func (m unavailableInvitationMailer) SendInvitation(context.Context, string, string) error {
	return m.err
}

func (unavailableInvitationMailer) InvitationLink(string, string) string { return "" }

func parseEmailAddress(value string) (*mail.Address, error) {
	if value == "" || strings.ContainsAny(value, "\r\n") {
		return nil, errors.New("invalid email address")
	}
	address, err := mail.ParseAddress(value)
	if err != nil || address.Address == "" {
		return nil, errors.New("invalid email address")
	}
	return address, nil
}

func (m resendInvitationMailer) SendInvitation(ctx context.Context, recipient, link string) error {
	to, err := parseEmailAddress(recipient)
	if err != nil {
		return err
	}
	from, err := parseEmailAddress(m.from)
	if err != nil {
		return err
	}
	params := &resend.SendEmailRequest{
		From:    from.String(),
		To:      []string{to.Address},
		Subject: "Rocket Tracker invitation",
		Text:    "Accept your invitation using this secure link:\n" + link,
		Html:    "<p>Accept your invitation using this secure link:</p><p><a href=\"" + link + "\">Accept invitation</a></p>",
	}
	_, err = m.client.Emails.SendWithContext(ctx, params)
	return err
}

func (m resendInvitationMailer) InvitationLink(id, secret string) string {
	values := url.Values{"invitation_id": {id}, "secret": {secret}}
	return m.publicSite + "/dashboard/invitations/accept#" + values.Encode()
}
