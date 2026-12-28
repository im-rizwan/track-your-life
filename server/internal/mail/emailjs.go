package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"muhasabah/server/internal/platform"
)

// EmailJS is the email service the app uses today. How an email looks is kept there, in one template for all of them.
// template.html is a copy of it: change both. It draws the code, and what is said about it, only if there is one.
type EmailJS struct {
	Account platform.EmailJS
	Address string // of the service; tests put their own here
	Client  *http.Client
}

// NewEmailJS sends through the real service.
func NewEmailJS(account platform.EmailJS) *EmailJS {
	road := http.DefaultTransport.(*http.Transport).Clone()
	road.DisableKeepAlives = true // or an email would arrive a little sooner when another one left just before
	return &EmailJS{account, "https://api.emailjs.com/api/v1.0/email/send", &http.Client{Timeout: 20 * time.Second, Transport: road}}
}

func (e *EmailJS) Send(ctx context.Context, l Letter) error {
	fields := map[string]any{
		"to_email": l.To, "subject": l.Subject,
		"title": strings.TrimSuffix(l.Subject, " - Muhasabah"), "paragraphs": strings.Split(l.Text, "\n\n"),
		"to_name": "User", "message": l.Text, "app_name": "Muhasabah", // only for the template from before
	}
	if l.Code != "" {
		fields["otp_code"], fields["purpose"], fields["expiry_minutes"] = l.Code, l.Purpose, strconv.Itoa(l.Minutes)
	}
	body, err := json.Marshal(map[string]any{
		"service_id": e.Account.ServiceID, "template_id": e.Account.TemplateID,
		"user_id": e.Account.PublicKey, "accessToken": e.Account.PrivateKey, "template_params": fields,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Address, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", errRefused, resp.StatusCode) // not its text: it may quote the address
	}
	return nil
}
