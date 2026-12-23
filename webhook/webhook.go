// Package webhook receives webhook deliveries from Forgejo, GitHub, Bitbucket
// Cloud and GitLab: it verifies their signature (GitLab's secret token),
// identifies the forge and event, and decodes the common payloads. It does not depend on any backend.
//
//	http.Handle("/hooks", webhook.Handler(secret, func(ctx context.Context, ev *webhook.Event) error {
//		if ev.Name == "push" {
//			push, err := ev.Push()
//			...
//		}
//		return nil
//	}))
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// MaxBodySize is the largest delivery Parse accepts (GitHub caps payloads at
// 25 MB).
const MaxBodySize = 25 << 20

var (
	// ErrMissingSignature is returned for an unsigned delivery.
	ErrMissingSignature = errors.New("webhook: delivery is not signed")
	// ErrInvalidSignature is returned when the signature does not match.
	ErrInvalidSignature = errors.New("webhook: invalid signature")
	// ErrUnknownForge is returned when no known event header is present.
	ErrUnknownForge = errors.New("webhook: not a Forgejo, GitHub, Bitbucket or GitLab delivery")
)

// Verify checks a delivery's HMAC-SHA256 signature. GitHub and Forgejo send
// X-Hub-Signature-256 ("sha256=<hex>"), Bitbucket sends X-Hub-Signature
// with the same format; Forgejo's own X-Forgejo-Signature (bare hex) is used
// when neither is present. GitHub's legacy SHA-1 X-Hub-Signature is ignored.
// GitLab signs nothing: its X-Gitlab-Token must be the secret itself, compared
// in constant time.
func Verify(body []byte, h http.Header, secret []byte) error {
	if len(secret) == 0 {
		return errors.New("webhook: empty secret")
	}
	if h.Get("X-Gitlab-Event") != "" {
		token := h.Get("X-Gitlab-Token")
		if token == "" {
			return ErrMissingSignature
		}
		if !hmac.Equal([]byte(token), secret) {
			return ErrInvalidSignature
		}
		return nil
	}
	var sig string
	if s := h.Get("X-Hub-Signature-256"); s != "" {
		var ok bool
		if sig, ok = strings.CutPrefix(s, "sha256="); !ok {
			return ErrInvalidSignature
		}
	} else if s, ok := strings.CutPrefix(h.Get("X-Hub-Signature"), "sha256="); ok {
		sig = s
	} else if sig = h.Get("X-Forgejo-Signature"); sig == "" {
		return ErrMissingSignature
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return ErrInvalidSignature
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return ErrInvalidSignature
	}
	return nil
}

// Event is a decoded delivery.
type Event struct {
	Forge gitoperationslib.Backend `json:"forge"`
	// Name is the event, e.g. "push", "pull_request", "release", or
	// GitHub's "ping". Bitbucket's event keys are mapped to these names where
	// they match ("repo:push" is "push"; "pullrequest:…" is "pull_request",
	// "pull_request_review", "issue_comment" or "pull_request_review_comment");
	// others keep their key. So are Forgejo's review events, which it calls
	// "pull_request_approved", "pull_request_rejected" and "pull_request_comment",
	// and its workflow events: "workflow_run_failure" is "workflow_run".
	Name string `json:"name"`
	// Key is what the forge calls a renamed event: Bitbucket's event key
	// (X-Event-Key), e.g. "pullrequest:fulfilled", or Forgejo's name for a
	// review or a workflow event. It is empty otherwise.
	Key      string `json:"key,omitzero"`
	Delivery string `json:"delivery"`        // unique delivery ID
	Action   string `json:"action,omitzero"` // e.g. "opened", "published"; empty for push
	Repo     string `json:"repo,omitzero"`   // "owner/name"; empty for events without a repository
	Sender   string `json:"sender"`          // login of the user who triggered the event
	// Payload is the JSON payload, for fields the typed accessors omit.
	Payload json.RawMessage `json:"payload,omitzero"`
}

// Parse reads, verifies and decodes a delivery. The request body is
// consumed.
func Parse(r *http.Request, secret []byte) (*Event, error) {
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, MaxBodySize))
	if err != nil {
		return nil, fmt.Errorf("webhook: read body: %w", err)
	}
	if err := Verify(body, r.Header, secret); err != nil {
		return nil, err
	}
	return Decode(r.Header, body)
}

// Decode identifies and decodes a delivery without verifying it; use Parse
// or call Verify first.
func Decode(h http.Header, body []byte) (*Event, error) {
	ev := &Event{}
	// Forgejo also sends X-GitHub-Event, so it must be checked first.
	switch {
	case h.Get("X-Forgejo-Event") != "":
		ev.Forge, ev.Name, ev.Delivery = gitoperationslib.BackendForgejo, h.Get("X-Forgejo-Event"), h.Get("X-Forgejo-Delivery")
	case h.Get("X-GitHub-Event") != "" && h.Get("X-Gitea-Event") == "":
		ev.Forge, ev.Name, ev.Delivery = gitoperationslib.BackendGitHub, h.Get("X-GitHub-Event"), h.Get("X-GitHub-Delivery")
	case h.Get("X-Event-Key") != "":
		return decodeBitbucket(h, body)
	case h.Get("X-Gitlab-Event") != "":
		return decodeGitLab(h, body)
	default:
		return nil, ErrUnknownForge
	}

	payload, err := jsonPayload(h, body)
	if err != nil {
		return nil, err
	}
	ev.Payload = payload

	var env struct {
		Action     string `json:"action"`
		Repository *struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		Sender *struct {
			Login string `json:"login"`
		} `json:"sender"`
		// Forgejo's workflow deliveries have neither of those at the top level.
		Run *struct {
			Repository *struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
			TriggerUser *struct {
				Login string `json:"login"`
			} `json:"trigger_user"`
		} `json:"run"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return nil, fmt.Errorf("webhook: decode %s payload: %w", ev.Name, err)
	}
	ev.Action = env.Action
	if ev.Forge == gitoperationslib.BackendForgejo && forgejoReviews[ev.Name] != "" {
		// Forgejo's action is "reviewed" whatever the verdict.
		ev.Key, ev.Name, ev.Action = ev.Name, "pull_request_review", "submitted"
	}
	if ev.Forge == gitoperationslib.BackendForgejo {
		for _, name := range []string{"workflow_run", "workflow_job"} {
			if strings.HasPrefix(ev.Name, name+"_") {
				ev.Key, ev.Name = ev.Name, name
			}
		}
	}
	if env.Repository != nil {
		ev.Repo = env.Repository.FullName
	}
	if env.Sender != nil {
		ev.Sender = env.Sender.Login
	}
	if env.Run != nil && env.Run.Repository != nil && ev.Repo == "" {
		ev.Repo = env.Run.Repository.FullName
	}
	if env.Run != nil && env.Run.TriggerUser != nil && ev.Sender == "" {
		ev.Sender = env.Run.TriggerUser.Login
	}
	return ev, nil
}

// jsonPayload unwraps form-encoded deliveries (payload=<json>).
func jsonPayload(h http.Header, body []byte) ([]byte, error) {
	ct, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	if ct != "application/x-www-form-urlencoded" {
		return body, nil
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, fmt.Errorf("webhook: decode form body: %w", err)
	}
	payload := form.Get("payload")
	if payload == "" {
		return nil, errors.New("webhook: form body has no payload field")
	}
	return []byte(payload), nil
}

// Handler returns an http.Handler that parses each delivery and passes it to
// fn. It answers 405 for non-POST requests, 401 for missing or invalid
// signatures, 400 for undecodable deliveries, 500 when fn fails and 204
// otherwise.
func Handler(secret []byte, fn func(context.Context, *Event) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ev, err := Parse(r, secret)
		switch {
		case errors.Is(err, ErrMissingSignature), errors.Is(err, ErrInvalidSignature):
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := fn(r.Context(), ev); err != nil {
			http.Error(w, "handler failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
