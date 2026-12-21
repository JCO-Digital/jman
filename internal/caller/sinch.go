package caller

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Sinch makes calls with Sinch's Voice API: a custom callout whose ICE
// connects the number with our caller ID and whose ACE reads the text,
// with a keypress menu for Menu calls. The menu's result (PIE) and the
// call's end (DiCE) go to the callback URL set on the Sinch application,
// jman-api's /api/paging/sinch/callback.
type Sinch struct {
	// Key and Secret are the Sinch application's key and secret.
	Key    string
	Secret string
	// CLI is the caller ID: Sinch accepts a call without one but never
	// connects it.
	CLI string
	// BaseURL is the Voice API's base URL; the EU one by default.
	BaseURL string
	// Locale is the text-to-speech language and voice, en-US by default.
	Locale string
	HTTP   *http.Client
}

// DefaultSinchURL is Sinch's Voice API in Europe.
const DefaultSinchURL = "https://calling-euc1.api.sinch.com"

// Name implements Caller.
func (s *Sinch) Name() string { return "sinch" }

// MenuAck is the menu's return value when 1 is pressed.
const MenuAck = "ack"

func (s *Sinch) locale() string {
	if s.Locale != "" {
		return s.Locale
	}
	return "en-US"
}

// svaml is a Sinch Voice API markup document: instructions and one action.
type svaml struct {
	Instructions []map[string]any `json:"instructions,omitempty"`
	Action       map[string]any   `json:"action"`
}

func (s *Sinch) ace(c Call) svaml {
	text := Truncate(c.Text)
	if !c.Menu {
		return svaml{
			Instructions: []map[string]any{
				{"name": "say", "text": text, "locale": s.locale()},
				{"name": "say", "text": "Again: " + text, "locale": s.locale()},
			},
			Action: map[string]any{"name": "hangup"},
		}
	}
	return svaml{Action: map[string]any{
		"name":   "runMenu",
		"locale": s.locale(),
		"barge":  true,
		"menus": []map[string]any{{
			"id":           "main",
			"mainPrompt":   "#tts[" + ttsSafe(text) + " Press 1 to acknowledge. Press 2 to hear this again.]",
			"repeatPrompt": "#tts[Press 1 to acknowledge. Press 2 to hear the message again.]",
			"repeats":      2,
			"maxDigits":    1,
			"timeoutMills": 10000,
			"options": []map[string]string{
				{"dtmf": "1", "action": "return(" + MenuAck + ")"},
				{"dtmf": "2", "action": "menu(main)"},
			},
		}},
	}}
}

// ttsSafe keeps a text from closing a #tts[...] prompt early or starting
// another prompt.
func ttsSafe(s string) string {
	return strings.NewReplacer("[", "(", "]", ")", ";", ",").Replace(s)
}

// Call implements Caller.
func (s *Sinch) Call(ctx context.Context, c Call) (string, error) {
	if !ValidNumber(c.To) {
		return "", fmt.Errorf("invalid phone number %q", c.To)
	}
	if s.Key == "" || s.Secret == "" || s.CLI == "" {
		return "", fmt.Errorf("sinch is not configured")
	}
	ice, err := json.Marshal(svaml{Action: map[string]any{
		"name":   "connectPstn",
		"number": c.To,
		"cli":    s.CLI,
	}})
	if err != nil {
		return "", err
	}
	ace, err := json.Marshal(s.ace(c))
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{
		"method": "customCallout",
		"customCallout": map[string]any{
			"ice":        string(ice),
			"ace":        string(ace),
			"enableDice": true,
		},
	})
	if err != nil {
		return "", err
	}

	base := s.BaseURL
	if base == "" {
		base = DefaultSinchURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(base, "/")+"/calling/v1/callouts", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(s.Key, s.Secret)

	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("sinch callout: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("sinch callout: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		CallID string `json:"callId"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.CallID == "" {
		return "", fmt.Errorf("sinch callout: no call ID in %q", string(raw))
	}
	return out.CallID, nil
}

// SinchCallback is a Sinch Voice API callback: the menu's result (pie) or
// the call's end (dice).
type SinchCallback struct {
	Event string `json:"event"`
	// Sinch's examples spell it callId, its schema callid.
	CallID     string `json:"callId"`
	CallIDAlt  string `json:"callid"`
	MenuResult *struct {
		MenuID      string `json:"menuId"`
		Type        string `json:"type"`
		Value       string `json:"value"`
		InputMethod string `json:"inputMethod"`
	} `json:"menuResult"`
	Result string `json:"result"`
	Reason string `json:"reason"`
}

// ID is the callback's call ID.
func (c *SinchCallback) ID() string {
	if c.CallID != "" {
		return c.CallID
	}
	return c.CallIDAlt
}

// SayAndHangup is the SVAML reply to a PIE callback that reads text and
// ends the call.
func (s *Sinch) SayAndHangup(text string) []byte {
	doc := svaml{Action: map[string]any{"name": "hangup"}}
	if text != "" {
		doc.Instructions = []map[string]any{{"name": "say", "text": Truncate(text), "locale": s.locale()}}
	}
	b, _ := json.Marshal(doc)
	return b
}

// callbackMaxSkew is how far a callback's x-timestamp may be from now.
const callbackMaxSkew = 10 * time.Minute

// VerifyCallback checks that a callback request was signed with the
// application's secret (Sinch's signed request: an HMAC-SHA256 over the
// method, the body's MD5, the content type, x-timestamp and the path) and
// is recent. body is the request's body, already read.
func (s *Sinch) VerifyCallback(r *http.Request, body []byte, now time.Time) error {
	auth := r.Header.Get("Authorization")
	scheme, rest, ok := strings.Cut(auth, " ")
	if !ok || !strings.EqualFold(scheme, "application") {
		return fmt.Errorf("no application signature")
	}
	key, sig, ok := strings.Cut(rest, ":")
	if !ok || key != s.Key {
		return fmt.Errorf("signature for another application")
	}
	ts := r.Header.Get("x-timestamp")
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return fmt.Errorf("bad x-timestamp %q", ts)
	}
	if d := now.Sub(t); d > callbackMaxSkew || d < -callbackMaxSkew {
		return fmt.Errorf("x-timestamp %s is too far from now", ts)
	}
	sum := md5.Sum(body)
	want, err := SinchSignature(s.Secret, r.Method, base64.StdEncoding.EncodeToString(sum[:]),
		r.Header.Get("Content-Type"), ts, r.URL.Path)
	if err != nil {
		return err
	}
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return fmt.Errorf("bad signature")
	}
	return nil
}

// SinchSignature is Sinch's request signature:
// Base64(HMAC-SHA256(Base64Decode(secret), method\ncontentMD5\ncontentType\nx-timestamp:ts\npath)).
func SinchSignature(secret, method, contentMD5, contentType, timestamp, path string) (string, error) {
	key, err := base64.StdEncoding.DecodeString(secret)
	if err != nil {
		return "", fmt.Errorf("sinch secret is not base64: %w", err)
	}
	toSign := method + "\n" + contentMD5 + "\n" + contentType + "\n" + "x-timestamp:" + timestamp + "\n" + path
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(toSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}
