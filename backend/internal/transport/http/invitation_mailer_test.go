package http

import (
	"context"
	"net/url"
	"testing"
)

func TestResendInvitationConfigurationAndFragmentLink(t *testing.T) {
	for _, key := range []string{
		"RESEND_API_KEY", "RESEND_FROM", "INVITATION_PUBLIC_URL",
	} {
		t.Setenv(key, "")
	}
	if mailer := newResendInvitationMailer(); mailer != nil {
		t.Fatalf("mailer without Resend API key = %#v", mailer)
	}

	t.Setenv("RESEND_API_KEY", "re_test")
	t.Setenv("RESEND_FROM", "invites@example.test")
	t.Setenv("INVITATION_PUBLIC_URL", "http://dashboard.example.test")
	if mailer := newResendInvitationMailer(); mailer == nil {
		t.Fatal("invalid public invitation URL did not fail configuration")
	} else if err := mailer.SendInvitation(context.Background(), "user@example.test", "https://dashboard.example.test"); err == nil {
		t.Fatal("invalid Resend configuration was accepted")
	}

	t.Setenv("INVITATION_PUBLIC_URL", "https://dashboard.example.test")
	mailer, ok := newResendInvitationMailer().(resendInvitationMailer)
	if !ok {
		t.Fatal("valid Resend configuration did not create a mailer")
	}
	link := mailer.InvitationLink("invitation-id", "secret+/=")
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	fragment, err := url.ParseQuery(parsed.EscapedFragment())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "https" || parsed.Host != "dashboard.example.test" ||
		parsed.Path != "/dashboard/invitations/accept" || parsed.RawQuery != "" ||
		fragment.Get("invitation_id") != "invitation-id" || fragment.Get("secret") != "secret+/=" {
		t.Fatalf("invitation link does not keep its secret in the URL fragment: %s", link)
	}

	t.Setenv("RESEND_FROM", "invalid\nsender")
	invalidSender := newResendInvitationMailer()
	if _, ok := invalidSender.(unavailableInvitationMailer); !ok {
		t.Fatalf("invalid Resend sender created mailer type %T", invalidSender)
	}
}
