package integrations

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrSignatureInvalid is returned when a delivery fails signature verification.
	ErrSignatureInvalid = errors.New("webhook signature verification failed")
	// ErrOutsideAccount is returned by Verify for an authentic delivery from
	// outside the integration's account, such as a project outside its group.
	ErrOutsideAccount = errors.New("delivery from outside the integration's account")
	// ErrStandardWebhooksKey is returned for a Standard Webhooks secret that
	// does not decode to a key.
	ErrStandardWebhooksKey = errors.New("a Standard Webhooks secret must be base64, with an optional whsec_ prefix")
)

// Standard Webhooks constants. The window bounds how far a delivery's
// timestamp may be from now.
const (
	StandardWebhooksSecretPrefix = "whsec_"
	standardWebhooksWindow       = 5 * time.Minute
)

// StandardWebhooksKey decodes a Standard Webhooks secret into its HMAC key.
func StandardWebhooksKey(secret string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, StandardWebhooksSecretPrefix))
	if err != nil || len(key) == 0 {
		return nil, ErrStandardWebhooksKey
	}
	return key, nil
}

// VerifyStandardWebhooks checks a Standard Webhooks v1 signature over
// "{webhook-id}.{webhook-timestamp}.{body}", in constant time, for a delivery
// whose timestamp is within five minutes of now.
func VerifyStandardWebhooks(secret string, headers http.Header, body []byte, now time.Time) error {
	key, err := StandardWebhooksKey(secret)
	if err != nil {
		return ErrSignatureInvalid
	}
	id, ts := headers.Get("webhook-id"), headers.Get("webhook-timestamp")
	sec, err := strconv.ParseInt(ts, 10, 64)
	if id == "" || err != nil {
		return ErrSignatureInvalid
	}
	if age := now.Sub(time.Unix(sec, 0)); age > standardWebhooksWindow || age < -standardWebhooksWindow {
		return ErrSignatureInvalid
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for entry := range strings.FieldsSeq(headers.Get("webhook-signature")) {
		encoded, ok := strings.CutPrefix(entry, "v1,")
		if !ok {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrSignatureInvalid
}

// EventAdapter verifies and reads one provider's webhook deliveries. The
// trigger pipeline (verify, match, template, dispatch, log) is the same for
// every adapter. The fields a trigger can read come from the provider's schema.
type EventAdapter interface {
	// Provider returns the adapter's stable identifier (e.g. "github").
	Provider() string
	// Verify checks the delivery signature against the source's signing secret.
	// Returns nil if the signature is valid, ErrSignatureInvalid otherwise.
	Verify(secret string, headers http.Header, body []byte) error
	// DeliveryID returns the provider's unique delivery id for redelivery dedup,
	// or "" if the provider supplies none. Adapters that carry the id in a header
	// ignore body; adapters that derive the id from payload content (e.g. a
	// content hash) use it.
	DeliveryID(headers http.Header, body []byte) string
	// EventType returns the canonical event type for the delivery.
	EventType(headers http.Header, body []byte) string
	// Schema returns the provider's schema in the kora format: event types
	// mapped to the JSON Schema of their payloads.
	Schema() []byte
}

// SenderIdentifier is implemented by adapters whose provider reports who
// caused an event. The adapter owns its provider's rules: which roles exist,
// and how ids compare.
type SenderIdentifier interface {
	// Sender reads the sender from the decoded body. ok is false when the event carries no sender.
	Sender(eventType string, body any) (s Sender, ok bool)
	// NormalizeID puts an id in the form Sender returns, for comparison.
	NormalizeID(id string) string
	// Roles lists the roles a restriction may name, with their labels.
	Roles() []SenderRole
}

// SenderRole is a role a provider reports, with the text the console shows.
type SenderRole struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Sender is who caused an event, as the provider reports it. ID and Roles
// serve the sender restriction. ExternalID is the provider's stable user id,
// the value an account link is keyed on, and Name is what the console shows.
type Sender struct {
	ID         string
	Roles      []string
	ExternalID string
	Name       string
}

// ChatAdapter is implemented by chat platform adapters. A trigger on a chat
// source reads the document ChatEvent returns, in the shape of the chat schema.
type ChatAdapter interface {
	// ChatEvent maps a decoded payload to the chat document. ok is true only
	// when user.id, conversation.id and thread.id are all non-empty.
	ChatEvent(eventType string, doc any) (event map[string]any, ok bool)
}

// IssuedSecret is implemented by adapters whose provider issues the signing
// secret. Their sources take the secret from the admin at create and rotate.
type IssuedSecret interface {
	ProviderIssuesSecret()
}

// Handshaker is implemented by adapters whose provider sends a verification
// request that expects a reply and is not a delivery.
type Handshaker interface {
	// Handshake returns the reply for a handshake request. ok is false for a delivery.
	Handshake(body []byte) (reply map[string]string, ok bool)
}

// VerifyHexHMACSHA256 checks that signature is the hex HMAC-SHA256 of body
// keyed by secret, in constant time.
func VerifyHexHMACSHA256(secret, signature string, body []byte) error {
	want, err := hex.DecodeString(signature)
	if err != nil {
		return ErrSignatureInvalid
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if !hmac.Equal(want, mac.Sum(nil)) {
		return ErrSignatureInvalid
	}
	return nil
}

// ResolvePath returns the value at a dotted path as a string. A missing path resolves empty.
func ResolvePath(doc any, key string) string {
	return strings.ReplaceAll(StringValue(ResolveNode(doc, key)), "\x00", "")
}

// ResolveNode returns the decoded value at a dotted path, nil when the path is missing.
func ResolveNode(doc any, key string) any {
	node := doc
	for seg := range strings.SplitSeq(key, ".") {
		switch n := node.(type) {
		case map[string]any:
			node = n[seg]
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(n) {
				return nil
			}
			node = n[i]
		default:
			return nil
		}
	}
	return node
}

// StringValue converts a decoded JSON value to the string a field resolves to.
func StringValue(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}
