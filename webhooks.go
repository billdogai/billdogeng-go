package billdogeng

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// WebhookToleranceSeconds is how far a delivery's timestamp may be from now.
//
// Verification follows the contract every BillDog server SDK shares,
// native-sdks/_test-fixtures/server/webhook_verify.json: the signature is the
// lowercase-hex HMAC-SHA256 of "{timestamp}.{raw body}", keyed with the whole
// secret (including "whsec_"). It is read from X-BillDog-Signature, from
// webhook-signature ("v1,<hex>" entries, both secrets during a rotation) and
// from X-Signature (comma-separated); any match passes. The timestamp
// (X-BillDog-Timestamp, else webhook-timestamp, else X-Timestamp, unix seconds)
// must be within the tolerance of now, so a captured delivery cannot be
// replayed later.
const WebhookToleranceSeconds = 300

// WebhookVerifyOptions tunes VerifyWebhookWithOptions.
type WebhookVerifyOptions struct {
	// ToleranceSeconds overrides WebhookToleranceSeconds when > 0.
	ToleranceSeconds int
	// Now overrides the current time (for tests).
	Now time.Time
}

// VerifyWebhook reports whether a delivery is signed with secret and recent.
// Pass the body exactly as received (the raw bytes), not a re-encoded value.
func VerifyWebhook(body []byte, headers http.Header, secret string) bool {
	return VerifyWebhookWithOptions(body, headers, secret, WebhookVerifyOptions{})
}

// VerifyWebhookWithOptions is VerifyWebhook with a tolerance or clock override.
func VerifyWebhookWithOptions(body []byte, headers http.Header, secret string, opts WebhookVerifyOptions) bool {
	timestamp := strings.TrimSpace(firstHeader(headers, "X-BillDog-Timestamp", "webhook-timestamp", "X-Timestamp"))
	if timestamp == "" || strings.Trim(timestamp, "0123456789") != "" {
		return false
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	tolerance := int64(WebhookToleranceSeconds)
	if opts.ToleranceSeconds > 0 {
		tolerance = int64(opts.ToleranceSeconds)
	}
	diff := now.Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > tolerance {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	expected := []byte(hex.EncodeToString(mac.Sum(nil)))
	ok := false
	for _, candidate := range webhookSignatures(headers) {
		if hmac.Equal([]byte(candidate), expected) {
			ok = true
		}
	}
	return ok
}

func firstHeader(headers http.Header, names ...string) string {
	for _, name := range names {
		if v := headerValue(headers, name); v != "" {
			return v
		}
	}
	return ""
}

// headerValue reads a header case-insensitively, also from a map built by hand
// with non-canonical keys.
func headerValue(headers http.Header, name string) string {
	if v := headers.Get(name); v != "" {
		return v
	}
	for k, vs := range headers {
		if strings.EqualFold(k, name) && len(vs) > 0 {
			return strings.Join(vs, ",")
		}
	}
	return ""
}

func webhookSignatures(headers http.Header) []string {
	var out []string
	if v := strings.TrimSpace(headerValue(headers, "X-BillDog-Signature")); v != "" {
		out = append(out, v)
	}
	for _, entry := range strings.Split(headerValue(headers, "webhook-signature"), " ") {
		if strings.HasPrefix(entry, "v1,") {
			out = append(out, entry[3:])
		}
	}
	for _, entry := range strings.Split(headerValue(headers, "X-Signature"), ",") {
		out = append(out, strings.TrimSpace(entry))
	}
	sigs := out[:0]
	for _, s := range out {
		if s != "" {
			sigs = append(sigs, strings.ToLower(s))
		}
	}
	return sigs
}
