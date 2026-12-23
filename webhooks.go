package bitmomo

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultWebhookTolerance is how old (or how far in the future) a delivery's
// signed sent_at may be.
const DefaultWebhookTolerance = 300 * time.Second

// WebhookRejectReason says why VerifyWebhookEvent refused a delivery.
type WebhookRejectReason string

// The reasons a delivery can be refused, matching every BitMomo SDK.
const (
	ReasonMissingSecret      WebhookRejectReason = "missing-secret"
	ReasonUnknownKeyVersion  WebhookRejectReason = "unknown-key-version"
	ReasonMalformedSignature WebhookRejectReason = "malformed-signature"
	ReasonBadSignature       WebhookRejectReason = "bad-signature"
	ReasonMissingTimestamp   WebhookRejectReason = "missing-timestamp"
	ReasonStaleTimestamp     WebhookRejectReason = "stale-timestamp"
	ReasonFutureTimestamp    WebhookRejectReason = "future-timestamp"
	ReasonTimestampMismatch  WebhookRejectReason = "timestamp-mismatch"
	ReasonVersionMismatch    WebhookRejectReason = "version-mismatch"
	ReasonMalformedEnvelope  WebhookRejectReason = "malformed-envelope"
)

// WebhookVerificationError is returned when a delivery is refused.
type WebhookVerificationError struct {
	Reason WebhookRejectReason
}

func (e *WebhookVerificationError) Error() string {
	return "bitmomo: webhook rejected: " + string(e.Reason)
}

// WebhookSecret is one signing secret and its version (the
// X-Webhook-Key-Version header).
type WebhookSecret struct {
	Version int
	Secret  string
}

// VerifyWebhookOptions are the inputs to VerifyWebhookEvent besides the body
// and signature.
type VerifyWebhookOptions struct {
	// Secrets are the candidate secrets. Keep the old and new one during the
	// 24 hours after a rotation.
	Secrets []WebhookSecret

	// Timestamp is the X-Webhook-Timestamp header ("" when absent).
	Timestamp string

	// KeyVersion is the X-Webhook-Key-Version header ("" when absent).
	KeyVersion string

	// Tolerance is the freshness window; 0 means DefaultWebhookTolerance.
	// A negative value rejects every delivery as malformed-envelope.
	Tolerance time.Duration

	// Now is the current time; zero means time.Now().
	Now time.Time
}

// WebhookEnvelope is the signed delivery coordinates from _meta.
type WebhookEnvelope struct {
	DeliveryID string
	Event      string
	Attempt    int
	SentAt     string
	// OccurredAt is nil when an older sender left it out.
	OccurredAt *string
	Sequence   int
	KeyVersion int
}

var (
	hexSigRe  = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	intRe     = regexp.MustCompile(`^\s*[+-]?[0-9]+\s*$`)
	rfc3339Re = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}:\d{2}(\.\d+)?([Zz]|[+-]\d{2}:\d{2})$`)
)

const maxSafeInt = 1<<53 - 1

// VerifyWebhookSignature reports whether signature (64 hex characters) is the
// HMAC-SHA256 of the raw payload with secret. The comparison is constant time.
func VerifyWebhookSignature(payload []byte, signature, secret string) bool {
	if secret == "" || !hexSigRe.MatchString(signature) {
		return false
	}
	got, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return hmac.Equal(got, mac.Sum(nil))
}

func parseTime(s string) (time.Time, bool) {
	if !rfc3339Re.MatchString(s) {
		return time.Time{}, false
	}
	normalized := strings.ToUpper(s[:19]) + s[19:]
	if last := normalized[len(normalized)-1]; last == 'z' {
		normalized = normalized[:len(normalized)-1] + "Z"
	}
	t, err := time.Parse(time.RFC3339Nano, normalized)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func safeInt(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	if i, err := n.Int64(); err == nil {
		if i > maxSafeInt || i < -maxSafeInt {
			return 0, false
		}
		return int(i), true
	}
	f, err := n.Float64()
	if err != nil || math.IsInf(f, 0) || f != math.Trunc(f) || math.Abs(f) > maxSafeInt {
		return 0, false
	}
	return int(f), true
}

func nonBlank(v any) bool {
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}

func reject(reason WebhookRejectReason) (*WebhookEnvelope, error) {
	return nil, &WebhookVerificationError{Reason: reason}
}

// VerifyWebhookEvent fully verifies one delivery. Pass the raw request body
// exactly as received. On success it returns the signed envelope; dedupe on
// its DeliveryID, because deliveries arrive at least once. On failure the
// error is a *WebhookVerificationError.
//
// Checks, in order: a secret exists for the key version; the signature is 64
// hex characters; the HMAC matches; the signed sent_at is within the
// tolerance; the unsigned headers equal the signed envelope; the envelope is
// complete.
func VerifyWebhookEvent(rawBody []byte, signature string, opts VerifyWebhookOptions) (*WebhookEnvelope, error) {
	if len(opts.Secrets) == 0 {
		return reject(ReasonMissingSecret)
	}
	var version int
	switch {
	case opts.KeyVersion != "":
		if !intRe.MatchString(opts.KeyVersion) {
			return reject(ReasonUnknownKeyVersion)
		}
		v, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(opts.KeyVersion), "+"))
		if err != nil {
			return reject(ReasonUnknownKeyVersion)
		}
		version = v
	case len(opts.Secrets) == 1:
		version = opts.Secrets[0].Version
	default:
		return reject(ReasonUnknownKeyVersion)
	}
	secret := ""
	for _, s := range opts.Secrets {
		if s.Version == version {
			secret = s.Secret
			break
		}
	}
	if secret == "" {
		return reject(ReasonUnknownKeyVersion)
	}

	if !hexSigRe.MatchString(signature) {
		return reject(ReasonMalformedSignature)
	}
	if !VerifyWebhookSignature(rawBody, signature, secret) {
		return reject(ReasonBadSignature)
	}

	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return reject(ReasonMissingTimestamp)
	}
	if dec.More() {
		return reject(ReasonMissingTimestamp)
	}
	top, _ := doc.(map[string]any)
	meta, _ := top["_meta"].(map[string]any)
	sentAt, _ := meta["sent_at"].(string)
	if sentAt == "" {
		return reject(ReasonMissingTimestamp)
	}

	tolerance := opts.Tolerance
	if tolerance == 0 {
		tolerance = DefaultWebhookTolerance
	}
	if tolerance < 0 {
		return reject(ReasonMalformedEnvelope)
	}
	sent, ok := parseTime(sentAt)
	if !ok {
		return reject(ReasonMissingTimestamp)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	skew := now.Sub(sent)
	if skew > tolerance {
		return reject(ReasonStaleTimestamp)
	}
	if skew < -tolerance {
		return reject(ReasonFutureTimestamp)
	}

	if opts.Timestamp != "" && opts.Timestamp != sentAt {
		return reject(ReasonTimestampMismatch)
	}
	metaVersion, hasMetaVersion := meta["key_version"].(json.Number)
	if hasMetaVersion {
		f, err := metaVersion.Float64()
		if err != nil || f != float64(version) {
			return reject(ReasonVersionMismatch)
		}
	}

	attempt, attemptOK := safeInt(meta["attempt"])
	sequence, sequenceOK := safeInt(meta["sequence"])
	signedVersion, signedVersionOK := safeInt(meta["key_version"])
	occurredRaw, hasOccurred := meta["occurred_at"]
	occurred, occurredIsString := occurredRaw.(string)
	if !nonBlank(meta["delivery_id"]) || !nonBlank(meta["event"]) ||
		!attemptOK || attempt < 1 || !sequenceOK || sequence < 1 ||
		!signedVersionOK || signedVersion < 1 {
		return reject(ReasonMalformedEnvelope)
	}
	if topEvent, hasTopEvent := top["event"]; hasTopEvent {
		if s, isString := topEvent.(string); !isString || s != meta["event"].(string) {
			return reject(ReasonMalformedEnvelope)
		}
	}
	if hasOccurred {
		if !occurredIsString {
			return reject(ReasonMalformedEnvelope)
		}
		if _, ok := parseTime(occurred); !ok {
			return reject(ReasonMalformedEnvelope)
		}
	}

	env := &WebhookEnvelope{
		DeliveryID: meta["delivery_id"].(string),
		Event:      meta["event"].(string),
		Attempt:    attempt,
		SentAt:     sentAt,
		Sequence:   sequence,
		KeyVersion: version,
	}
	if hasOccurred {
		env.OccurredAt = &occurred
	}
	return env, nil
}

// DeliveryDedupeCache is an in-memory, concurrency-safe record of processed
// delivery IDs. Seen records an ID before your work is done, so call Forget
// when that work fails. Use durable storage instead when processing a delivery
// twice would cause a second effect.
type DeliveryDedupeCache struct {
	mu   sync.Mutex
	ttl  time.Duration
	seen map[string]time.Time
	now  func() time.Time
}

// NewDeliveryDedupeCache returns a cache whose entries expire after ttl
// (0 means 48 hours; retries go on for about 24).
func NewDeliveryDedupeCache(ttl time.Duration) *DeliveryDedupeCache {
	if ttl <= 0 {
		ttl = 48 * time.Hour
	}
	return &DeliveryDedupeCache{ttl: ttl, seen: map[string]time.Time{}, now: time.Now}
}

// Seen reports whether deliveryID was already recorded (skip it) and records
// it otherwise.
func (c *DeliveryDedupeCache) Seen(deliveryID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if expires, ok := c.seen[deliveryID]; ok && expires.After(now) {
		return true
	}
	if len(c.seen) >= 1024 {
		for id, expires := range c.seen {
			if !expires.After(now) {
				delete(c.seen, id)
			}
		}
	}
	c.seen[deliveryID] = now.Add(c.ttl)
	return false
}

// Forget removes a recorded deliveryID. Call it when your work on a delivery
// failed: otherwise Seen skips the retry as a duplicate and the event is lost.
func (c *DeliveryDedupeCache) Forget(deliveryID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.seen, deliveryID)
}

// Len returns the number of recorded deliveries.
func (c *DeliveryDedupeCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.seen)
}
