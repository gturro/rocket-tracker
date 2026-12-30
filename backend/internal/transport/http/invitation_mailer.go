package http

import (
	"context"
	"errors"
	"html"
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
		Html:    invitationHTML(link),
	}
	_, err = m.client.Emails.SendWithContext(ctx, params)
	return err
}

func invitationHTML(link string) string {
	return `<!DOCTYPE html><html lang="en" xmlns="http://www.w3.org/1999/xhtml"><head>` +
		`<meta charset="utf-8"/><meta name="viewport" content="width=device-width, initial-scale=1"/><meta http-equiv="X-UA-Compatible" content="IE=edge"/><meta name="x-apple-disable-message-reformatting"/><meta name="format-detection" content="telephone=no,address=no,email=no,date=no"/><meta name="color-scheme" content="dark"/><meta name="supported-color-schemes" content="dark"/>` +
		`<title>Your invitation to Rocket Tracker Mission Control</title><!--[if mso]><xml><o:OfficeDocumentSettings><o:PixelsPerInch>96</o:PixelsPerInch></o:OfficeDocumentSettings></xml><![endif]-->` +
		`<link href="https://fonts.googleapis.com/css2?family=Geist:wght@400;500;600&amp;family=Geist+Mono:wght@500;600&amp;display=swap" rel="stylesheet"/>` +
		`<style>html,body{margin:0!important;padding:0!important;width:100%!important}body{-webkit-text-size-adjust:100%;-ms-text-size-adjust:100%;background-color:#050607}table,td{mso-table-lspace:0pt;mso-table-rspace:0pt;border-collapse:collapse}img{border:0;outline:none;text-decoration:none}a{text-decoration:none}.email-button:hover{background-color:#d8dde3!important}@media (max-width:520px){.email-outer{padding:40px 16px 48px!important}.email-panel-body{padding:48px 16px!important}.email-button-link{padding:17px 26px!important}}</style></head>` +
		`<body style="margin:0; padding:0; background-color:#050607; color:#f3f5f7;"><div style="display:none; max-height:0; max-width:0; overflow:hidden; mso-hide:all; font-size:1px; line-height:1px; color:#050607; opacity:0;">One tap opens your invitation.&#847;&zwnj;&nbsp;&#847;&zwnj;&nbsp;&#847;&zwnj;&nbsp;&#847;&zwnj;&nbsp;</div>` +
		`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="#050607" style="width:100%; background-color:#050607;"><tr><td class="email-outer" align="center" style="padding:64px 24px 72px; background-color:#050607; background-image:radial-gradient(120% 70% at 50% 0%, rgba(143,199,255,0.10) 0%, rgba(5,6,7,0) 62%);">` +
		`<table role="presentation" width="560" cellpadding="0" cellspacing="0" border="0" style="width:100%; max-width:560px;"><tr><td style="padding:0 2px 20px;"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0"><tr><td width="34" valign="middle" style="width:34px;"><table role="presentation" width="34" cellpadding="0" cellspacing="0" border="0" align="left" style="width:34px;"><tr>` +
		`<td align="center" valign="middle" height="34" bgcolor="#0d1015" style="height:34px; width:34px; border:1px solid #2b3138; border-radius:2px; background-color:#0d1015; color:#f3f5f7; font-family:'Geist','Helvetica Neue',Helvetica,Arial,sans-serif; font-size:13px; line-height:1; mso-line-height-rule:exactly;" aria-hidden="true">&#9650;</td></tr></table></td>` +
		`<td valign="middle" style="padding-left:11px;"><p style="margin:0; font-family:'Geist Mono','SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace; font-size:12px; font-weight:600; line-height:1.2; letter-spacing:0.18em; color:#f3f5f7;">ROCKET TRACKER</p><p style="margin:4px 0 0; font-family:'Geist Mono','SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace; font-size:9px; font-weight:500; line-height:1.2; letter-spacing:0.24em; color:#77808b;">MISSION CONTROL</p></td></tr></table></td></tr>` +
		`<tr><td bgcolor="#0a0c0f" style="border:1px solid #1d2228; border-radius:2px; background-color:#0a0c0f; box-shadow:inset 0 1px 0 rgba(255,255,255,0.04);"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0"><tr><td style="padding:15px 22px; border-bottom:1px solid #1a1e23;"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0"><tr>` +
		`<td align="left" valign="middle" style="font-family:'Geist Mono','SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace; font-size:9.5px; font-weight:500; line-height:1.2; letter-spacing:0.2em; text-transform:uppercase; color:#9ba3ad; white-space:nowrap;"><span aria-hidden="true" style="display:inline-block; width:14px; height:1px; background-color:#8fc7ff; vertical-align:middle; margin-right:9px;"></span>Invitation</td>` +
		`<td align="right" valign="middle" style="font-family:'Geist Mono','SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace; font-size:9.5px; font-weight:500; line-height:1.2; letter-spacing:0.2em; text-transform:uppercase; color:#77808b; white-space:nowrap;">Secure link<span aria-hidden="true" style="display:inline-block; width:6px; height:6px; background-color:#8fc7ff; vertical-align:middle; margin-left:8px;"></span></td></tr></table></td></tr>` +
		`<tr><td class="email-panel-body" align="center" bgcolor="#0a0c0f" style="padding:64px 24px; background-color:#0a0c0f; background-image:radial-gradient(70% 110% at 50% 50%, rgba(143,199,255,0.10) 0%, rgba(10,12,15,0) 72%), linear-gradient(to right, rgba(255,255,255,0.025) 1px, transparent 1px), linear-gradient(to bottom, rgba(255,255,255,0.025) 1px, transparent 1px); background-size:auto, 36px 36px, 36px 36px;">` +
		`<table role="presentation" cellpadding="0" cellspacing="0" border="0" align="center"><tr><td align="center" style="padding:4px; border:1px solid #262c33; border-radius:4px;"><table role="presentation" cellpadding="0" cellspacing="0" border="0" align="center"><tr><td class="email-button" align="center" bgcolor="#f3f5f7" style="border-radius:2px; background-color:#f3f5f7;">` +
		`<a class="email-button-link" href="` + html.EscapeString(link) + `" target="_blank" rel="noopener" style="display:inline-block; padding:18px 34px; border-radius:2px; font-family:'Geist','Helvetica Neue',Helvetica,Arial,sans-serif; font-size:12.5px; font-weight:600; line-height:1; letter-spacing:0.16em; text-transform:uppercase; color:#060708; text-decoration:none;">Open invitation&nbsp;&nbsp;<span aria-hidden="true" style="font-family:'Geist Mono','SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace; font-weight:500;">&#8594;</span></a>` +
		`</td></tr></table></td></tr></table></td></tr></table></td></tr></table></td></tr></table></body></html>`
}

func (m resendInvitationMailer) InvitationLink(id, secret string) string {
	values := url.Values{"invitation_id": {id}, "secret": {secret}}
	return m.publicSite + "/dashboard/invitations/accept#" + values.Encode()
}
