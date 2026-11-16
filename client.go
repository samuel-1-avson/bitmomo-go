// Package bitmomo is the BitMomo merchant SDK for Go: accept crypto payments
// and verify BitMomo webhooks.
//
//	import bitmomo "go.bitmomo.app/merchant"
//
//	client, err := bitmomo.NewClient(os.Getenv("BITMOMO_API_KEY"), "https://api.dev.bitmomo.app")
//	payment, err := client.CreatePayment(ctx, bitmomo.CreatePaymentParams{
//		Amount:         "150.00",
//		CryptoType:     "USDT_TRC20",
//		IdempotencyKey: "order-1001",
//	})
//
// Reads retry on 429 and 5xx. Writes are never retried for you: keep the
// idempotency key and retry with the same one. Redirects are refused so the
// API key is never sent to another host.
//
// Guides and the API reference: https://docs.bitmomo.app
package bitmomo

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Version is the SDK version, sent in the User-Agent header.
const Version = "0.1.0"

const (
	defaultTimeout    = 30 * time.Second
	defaultMaxRetries = 2
	maxRetryAfter     = 60 * time.Second
	maxResponseBytes  = 10 << 20
	networkMessage    = "Network error — check your connection and base URL"
)

// Client calls the BitMomo merchant API with one API key. It is safe for
// concurrent use.
type Client struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
	maxRetries int
	userAgent  string
	sleep      func(ctx context.Context, d time.Duration) error
}

// Option configures a Client.
type Option func(*Client)

// WithHTTPClient uses your own *http.Client (for proxies, custom transports
// or tests). The SDK copies it and refuses redirects on the copy.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			copied := *hc
			c.httpClient = &copied
		}
	}
}

// WithTimeout sets the per-request timeout (default 30 seconds).
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.httpClient.Timeout = d }
}

// WithMaxRetries sets how many times reads are retried on 429 and 5xx (default 2).
func WithMaxRetries(n int) Option {
	return func(c *Client) {
		if n >= 0 {
			c.maxRetries = n
		}
	}
}

// NewClient returns a client for baseURL, which must be an HTTPS origin such
// as https://api.dev.bitmomo.app (plain HTTP is allowed only for localhost).
func NewClient(apiKey, baseURL string, opts ...Option) (*Client, error) {
	if apiKey == "" {
		return nil, errors.New("bitmomo: apiKey is required")
	}
	origin, err := apiOrigin(baseURL)
	if err != nil {
		return nil, err
	}
	c := &Client{
		apiKey:     apiKey,
		baseURL:    origin,
		httpClient: &http.Client{Timeout: defaultTimeout},
		maxRetries: defaultMaxRetries,
		userAgent:  "bitmomo-go/" + Version,
		sleep:      sleepContext,
	}
	for _, opt := range opts {
		opt(c)
	}
	c.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, nil
}

// BaseURL returns the normalized API origin.
func (c *Client) BaseURL() string { return c.baseURL }

func apiOrigin(raw string) (string, error) {
	invalid := errors.New("bitmomo: an explicit valid baseURL is required")
	if raw == "" {
		return "", invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", invalid
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", invalid
		}
	}
	scheme := strings.ToLower(u.Scheme)
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if (scheme != "https" && !(scheme == "http" && loopback)) ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return "", errors.New("bitmomo: baseURL must be an HTTPS origin (loopback HTTP is allowed), without credentials, path, query or fragment")
	}
	hostport := host
	if strings.Contains(host, ":") {
		hostport = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		hostport = net.JoinHostPort(host, port)
	}
	return scheme + "://" + hostport, nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// NewIdempotencyKey returns a random UUID (version 4). Keep it with the
// business intent and reuse it when you retry.
func NewIdempotencyKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("bitmomo: crypto/rand failed: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type call struct {
	method  string
	path    string
	query   url.Values
	body    any
	headers map[string]string
}

func (c *Client) do(ctx context.Context, in call, out any) error {
	var payload []byte
	if in.body != nil {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(in.body); err != nil {
			return &Error{Code: "INVALID_REQUEST", Message: "bitmomo: could not encode the request: " + err.Error(), Err: err}
		}
		payload = bytes.TrimRight(buf.Bytes(), "\n")
	}
	target := c.baseURL + in.path
	if len(in.query) > 0 {
		target += "?" + in.query.Encode()
	}
	for attempt := 0; ; attempt++ {
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, in.method, target, body)
		if err != nil {
			return &Error{Code: "INVALID_REQUEST", Message: "bitmomo: " + err.Error(), Err: err}
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-API-Key", c.apiKey)
		req.Header.Set("User-Agent", c.userAgent)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range in.headers {
			req.Header.Set(k, v)
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return &Error{Code: "NETWORK_ERROR", Message: networkMessage, Err: err}
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return &Error{Code: "NETWORK_ERROR", Message: networkMessage, Err: readErr}
		}
		status := resp.StatusCode
		if in.method == http.MethodGet && attempt < c.maxRetries && (status == 429 || (status >= 500 && status <= 599)) {
			if err := c.sleep(ctx, retryDelay(resp.Header.Get("Retry-After"), attempt)); err != nil {
				return &Error{Code: "NETWORK_ERROR", Message: networkMessage, Err: err}
			}
			continue
		}
		if status < 200 || status > 299 {
			return errorFromResponse(status, string(data))
		}
		if out == nil {
			return nil
		}
		if len(data) == 0 {
			return schemaError(nil, "the response body is empty")
		}
		if err := json.Unmarshal(data, out); err != nil {
			return schemaError(err, "the response does not match the contract: %v", err)
		}
		if v, ok := out.(validator); ok {
			if err := v.validate(); err != nil {
				return schemaError(err, "%v", err)
			}
		}
		return nil
	}
}

func retryDelay(header string, attempt int) time.Duration {
	if header != "" {
		if seconds, err := strconv.ParseFloat(strings.TrimSpace(header), 64); err == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds >= 0 {
			d := time.Duration(seconds * float64(time.Second))
			if d > maxRetryAfter {
				d = maxRetryAfter
			}
			return d
		}
	}
	return time.Duration(250*(1<<attempt)) * time.Millisecond
}

func segment(name, value string) (string, error) {
	if value == "" {
		return "", &Error{Code: "INVALID_REQUEST", Message: "bitmomo: " + name + " is required"}
	}
	return url.PathEscape(value), nil
}

func invalid(format string, args ...any) *Error {
	return &Error{Code: "INVALID_REQUEST", Message: "bitmomo: " + fmt.Sprintf(format, args...)}
}

// CreatePaymentParams are the inputs to CreatePayment. Amount is in GHS.
type CreatePaymentParams struct {
	Amount         Decimal        `json:"amount"`
	CryptoType     string         `json:"crypto_type"`
	IdempotencyKey string         `json:"idempotency_key,omitempty"`
	Description    string         `json:"description,omitempty"`
	OrderID        string         `json:"order_id,omitempty"`
	CustomerID     string         `json:"customer_id,omitempty"`
	GuestSessionID string         `json:"guest_session_id,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	CallbackURL    string         `json:"callback_url,omitempty"`
	RedirectURL    string         `json:"redirect_url,omitempty"`
	FiatCurrency   string         `json:"fiat_currency,omitempty"`
}

// CreatePayment creates a payment. Set IdempotencyKey and reuse it on retry
// so a retried request cannot create a second payment.
func (c *Client) CreatePayment(ctx context.Context, p CreatePaymentParams) (*CreatedPayment, error) {
	if !p.Amount.Valid() {
		return nil, invalid("Amount must be a decimal such as \"150.00\", got %q", p.Amount)
	}
	if p.CryptoType == "" {
		return nil, invalid("CryptoType is required")
	}
	out := &CreatedPayment{}
	if err := c.do(ctx, call{method: http.MethodPost, path: "/api/v1/gateway/payments", body: p}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetPayment returns the full payment.
func (c *Client) GetPayment(ctx context.Context, paymentID string) (*Payment, error) {
	id, err := segment("paymentID", paymentID)
	if err != nil {
		return nil, err
	}
	out := &Payment{}
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/gateway/payments/" + id}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetPaymentStatus returns the payment's current status. Unknown values are
// refused rather than passed on.
func (c *Client) GetPaymentStatus(ctx context.Context, paymentID string) (PaymentStatus, error) {
	id, err := segment("paymentID", paymentID)
	if err != nil {
		return "", err
	}
	var raw json.RawMessage
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/payments/" + id + "/status"}, &raw); err != nil {
		return "", err
	}
	var status string
	if err := json.Unmarshal(raw, &status); err != nil || !knownStatus(status) {
		return "", &Error{Status: 500, Code: "INTERNAL_ERROR", Message: "Unexpected payment status payload for " + paymentID}
	}
	return PaymentStatus(status), nil
}

// ListPaymentsParams filter ListPayments. Zero values are left out.
type ListPaymentsParams struct {
	Page   int           `json:"page,omitempty"`
	Limit  int           `json:"limit,omitempty"`
	Status PaymentStatus `json:"status,omitempty"`
}

// ListPayments returns a page of payments, newest first. Limit is 1 to 100.
func (c *Client) ListPayments(ctx context.Context, p ListPaymentsParams) (*PaymentList, error) {
	q := url.Values{}
	if p.Page != 0 {
		q.Set("page", strconv.Itoa(p.Page))
	}
	if p.Limit != 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Status != "" {
		q.Set("status_filter", string(p.Status))
	}
	out := &PaymentList{}
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/gateway/payments", query: q}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// PayoutParams are the inputs to RequestPayout. IdempotencyKey is required.
type PayoutParams struct {
	Amount           Decimal `json:"amount"`
	IdempotencyKey   string  `json:"idempotency_key"`
	SettlementMethod string  `json:"settlement_method,omitempty"`
}

// RequestPayout withdraws to the merchant's payout method. Mint
// IdempotencyKey once per payout (NewIdempotencyKey) and reuse it on retry;
// the server then returns the original payout instead of paying twice.
func (c *Client) RequestPayout(ctx context.Context, p PayoutParams) (*PayoutResponse, error) {
	key := strings.TrimSpace(p.IdempotencyKey)
	if key == "" {
		return nil, &Error{
			Code: "MISSING_IDEMPOTENCY_KEY",
			Message: "bitmomo: RequestPayout requires IdempotencyKey. Mint one with NewIdempotencyKey() and reuse it " +
				"across retries; a fresh key per call creates a second withdrawal.",
		}
	}
	if !p.Amount.Valid() {
		return nil, invalid("Amount must be a decimal such as \"150.00\", got %q", p.Amount)
	}
	body := struct {
		Amount           Decimal `json:"amount"`
		SettlementMethod string  `json:"settlement_method,omitempty"`
	}{p.Amount, p.SettlementMethod}
	out := &PayoutResponse{}
	err := c.do(ctx, call{method: http.MethodPost, path: "/api/v1/gateway/payouts", body: body, headers: map[string]string{"Idempotency-Key": key}}, out)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetRates returns current rates, sorted by crypto type then fiat currency.
func (c *Client) GetRates(ctx context.Context) ([]ExchangeRate, error) {
	var raw json.RawMessage
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/rates"}, &raw); err != nil {
		return nil, err
	}
	return parseRates(raw)
}

func parseRates(raw []byte) ([]ExchangeRate, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, schemaError(err, "expected an object for the rates response")
	}
	assetsRaw, ok := doc["ASSETS"]
	if !ok {
		assetsRaw, ok = doc["assets"]
	}
	if !ok {
		return []ExchangeRate{}, nil
	}
	var assets map[string]json.RawMessage
	if err := json.Unmarshal(assetsRaw, &assets); err != nil {
		return nil, schemaError(err, "rates.assets must be an object")
	}
	out := []ExchangeRate{}
	for symbol, legsRaw := range assets {
		var legs map[string]json.RawMessage
		if err := json.Unmarshal(legsRaw, &legs); err != nil {
			continue
		}
		for fiat, rateRaw := range legs {
			rate, err := rateDecimal(rateRaw)
			if err != nil {
				return nil, schemaError(err, "rates.%s.%s must be a decimal", symbol, fiat)
			}
			out = append(out, ExchangeRate{CryptoType: symbol, FiatCurrency: fiat, Rate: rate})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CryptoType != out[j].CryptoType {
			return out[i].CryptoType < out[j].CryptoType
		}
		return out[i].FiatCurrency < out[j].FiatCurrency
	})
	return out, nil
}

// rateDecimal accepts a decimal string or a JSON number; numbers keep their
// exact text, with integral values written without a fraction.
func rateDecimal(raw json.RawMessage) (Decimal, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if !decimalRe.MatchString(s) {
			return "", fmt.Errorf("not a decimal: %q", s)
		}
		return Decimal(s), nil
	}
	text := strings.TrimSpace(string(raw))
	if decimalRe.MatchString(text) {
		if i := strings.IndexByte(text, '.'); i >= 0 && strings.Trim(text[i+1:], "0") == "" {
			text = text[:i]
		}
		return Decimal(text), nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return "", fmt.Errorf("not a number: %s", text)
	}
	return Decimal(strconv.FormatFloat(f, 'f', -1, 64)), nil
}

// GetBalances returns the merchant's balances in the key's environment.
func (c *Client) GetBalances(ctx context.Context) (*Balances, error) {
	out := &Balances{}
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/gateway/balances"}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetWebhookConfig returns the webhook settings.
func (c *Client) GetWebhookConfig(ctx context.Context) (*WebhookConfig, error) {
	out := &WebhookConfig{}
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/gateway/webhooks/config"}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateWebhookConfigParams replace the webhook settings.
type UpdateWebhookConfigParams struct {
	URL      string   `json:"url"`
	Events   []string `json:"events"`
	IsActive *bool    `json:"is_active,omitempty"`
}

// UpdateWebhookConfig replaces the webhook settings. A first-time setup
// returns the signing secret once, in WebhookConfig.Secret.
func (c *Client) UpdateWebhookConfig(ctx context.Context, p UpdateWebhookConfigParams) (*WebhookConfig, error) {
	if p.URL == "" {
		return nil, invalid("URL is required")
	}
	if p.Events == nil {
		p.Events = []string{}
	}
	out := &WebhookConfig{}
	if err := c.do(ctx, call{method: http.MethodPut, path: "/api/v1/gateway/webhooks/config", body: p}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// RotateWebhookSecret issues a new signing secret. Keep accepting the old one
// for the grace period while your receiver switches over.
func (c *Client) RotateWebhookSecret(ctx context.Context) (*RotatedWebhookSecret, error) {
	out := &RotatedWebhookSecret{}
	if err := c.do(ctx, call{method: http.MethodPost, path: "/api/v1/gateway/webhooks/config/rotate"}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteWebhookConfig removes the webhook settings.
func (c *Client) DeleteWebhookConfig(ctx context.Context) error {
	return c.do(ctx, call{method: http.MethodDelete, path: "/api/v1/gateway/webhooks/config"}, nil)
}

// CreatePaymentLinkParams are the inputs to CreatePaymentLink. Zero values are left out.
type CreatePaymentLinkParams struct {
	Name             string   `json:"name"`
	Slug             string   `json:"slug,omitempty"`
	PresetAmountGHS  *float64 `json:"preset_amount_ghs,omitempty"`
	PresetCryptoType string   `json:"preset_crypto_type,omitempty"`
	AllowedCryptos   []string `json:"allowed_cryptos,omitempty"`
	Description      string   `json:"description,omitempty"`
	NoteForCustomer  string   `json:"note_for_customer,omitempty"`
	IsActive         *bool    `json:"is_active,omitempty"`
}

// CreatePaymentLink creates a reusable payment link.
func (c *Client) CreatePaymentLink(ctx context.Context, p CreatePaymentLinkParams) (*PaymentLink, error) {
	if p.Name == "" {
		return nil, invalid("Name is required")
	}
	out := &PaymentLink{}
	if err := c.do(ctx, call{method: http.MethodPost, path: "/api/v1/gateway/payment-links", body: p}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListPaymentLinks returns every payment link.
func (c *Client) ListPaymentLinks(ctx context.Context) ([]PaymentLink, error) {
	out := &paymentLinks{}
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/gateway/payment-links"}, out); err != nil {
		return nil, err
	}
	if out.PaymentLinks == nil {
		return []PaymentLink{}, nil
	}
	return out.PaymentLinks, nil
}

// GetPaymentLink returns one payment link with its statistics.
func (c *Client) GetPaymentLink(ctx context.Context, linkID string) (*PaymentLink, error) {
	id, err := segment("linkID", linkID)
	if err != nil {
		return nil, err
	}
	out := &PaymentLink{}
	if err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/gateway/payment-links/" + id}, out); err != nil {
		return nil, err
	}
	return out, nil
}

// Bool returns a pointer to b, for optional fields such as IsActive.
func Bool(b bool) *bool { return &b }

// Float64 returns a pointer to f, for optional fields such as PresetAmountGHS.
func Float64(f float64) *float64 { return &f }
