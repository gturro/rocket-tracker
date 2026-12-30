package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/resend/resend-go/v4"
	"golang.org/x/net/html"
)

func TestResendInvitationSendsHTML(t *testing.T) {
	requests := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		requests <- body
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"email-id"}`))
	}))
	defer server.Close()

	client := resend.NewClient("re_test")
	baseURL, err := url.Parse(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	client.BaseURL = baseURL
	mailer := resendInvitationMailer{client: client, from: "invites@example.test", publicSite: "https://dashboard.example.test"}

	for _, link := range []string{
		mailer.InvitationLink("invitation-id", "secret+/="),
		`https://dashboard.example.test/invite?value="&next=<test>`,
	} {
		if err := mailer.SendInvitation(context.Background(), "user@example.test", link); err != nil {
			t.Fatal(err)
		}
		var message struct {
			HTML string `json:"html"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(<-requests, &message); err != nil {
			t.Fatal(err)
		}
		if message.Text != "Accept your invitation using this secure link:\n"+link {
			t.Fatalf("plain-text invitation = %q", message.Text)
		}
		if strings.ContainsAny(message.HTML, "\r\n") || !strings.Contains(message.HTML, "<!--[if mso]>") ||
			!strings.Contains(message.HTML, "<![endif]-->") || !strings.Contains(message.HTML, "ROCKET TRACKER") {
			t.Fatalf("HTML invitation is missing minified template content: %q", message.HTML)
		}
		document, err := html.Parse(strings.NewReader(message.HTML))
		if err != nil {
			t.Fatal(err)
		}
		var links []*html.Node
		var visit func(*html.Node)
		visit = func(node *html.Node) {
			if node.Type == html.ElementNode && node.Data == "a" {
				links = append(links, node)
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				visit(child)
			}
		}
		visit(document)
		if len(links) != 1 {
			t.Fatalf("got %d invitation links, want 1", len(links))
		}
		var href string
		for _, attribute := range links[0].Attr {
			if attribute.Key == "href" {
				href = attribute.Val
			}
		}
		if href != link || len(links[0].Attr) != 5 {
			t.Fatalf("invitation link attributes = %#v, want href %q", links[0].Attr, link)
		}
	}
}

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
