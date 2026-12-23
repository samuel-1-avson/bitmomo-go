package bitmomo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"
	"time"
)

type scripted struct {
	mu        sync.Mutex
	responses []func(http.ResponseWriter)
	requests  []*http.Request
}

func (s *scripted) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Clone(context.Background()))
	next := s.responses[0]
	if len(s.responses) > 1 {
		s.responses = s.responses[1:]
	}
	s.mu.Unlock()
	next(w)
}

func (s *scripted) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *scripted) first() *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[0]
}

func reply(status int, body string, headers ...string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		for i := 0; i+1 < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func newTestClient(t *testing.T, s *scripted, opts ...Option) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	c, err := NewClient(testKey, srv.URL, opts...)
	if err != nil {
		t.Fatal(err)
	}
	var sleeps []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return nil
	}
	return c, &sleeps
}

func asError(t *testing.T, err error) *Error {
	t.Helper()
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("want *bitmomo.Error, got %T %v", err, err)
	}
	return apiErr
}

func TestReadsRetryOn429And5xx(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){
		reply(503, ""),
		reply(429, "", "Retry-After", "2"),
		reply(200, `"completed"`),
	}}
	c, sleeps := newTestClient(t, s)
	status, err := c.GetPaymentStatus(context.Background(), "p-1")
	if err != nil || status != StatusCompleted {
		t.Fatalf("got %q, %v", status, err)
	}
	if s.count() != 3 {
		t.Fatalf("requests = %d", s.count())
	}
	want := []time.Duration{250 * time.Millisecond, 2 * time.Second}
	if len(*sleeps) != 2 || (*sleeps)[0] != want[0] || (*sleeps)[1] != want[1] {
		t.Fatalf("sleeps = %v", *sleeps)
	}
}

func TestReadsStopAfterMaxRetries(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(502, "")}}
	c, _ := newTestClient(t, s)
	_, err := c.GetBalances(context.Background())
	e := asError(t, err)
	if e.Status != 502 || e.Code != "BAD_GATEWAY" || !e.Retriable || s.count() != 3 {
		t.Fatalf("got %+v after %d requests", e, s.count())
	}
}

func TestMaxRetriesZero(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(503, "")}}
	c, _ := newTestClient(t, s, WithMaxRetries(0))
	_, _ = c.GetBalances(context.Background())
	if s.count() != 1 {
		t.Fatalf("requests = %d", s.count())
	}
}

func TestRetryAfterIsCapped(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(503, "", "Retry-After", "86400"), reply(200, `"pending"`)}}
	c, sleeps := newTestClient(t, s)
	if _, err := c.GetPaymentStatus(context.Background(), "p-1"); err != nil {
		t.Fatal(err)
	}
	if len(*sleeps) != 1 || (*sleeps)[0] != time.Minute {
		t.Fatalf("sleeps = %v", *sleeps)
	}
}

func TestWritesAreNeverRetried(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(503, "")}}
	c, _ := newTestClient(t, s)
	_, err := c.CreatePayment(context.Background(), CreatePaymentParams{Amount: "10", CryptoType: "USDT_TRC20"})
	if asError(t, err).Status != 503 || s.count() != 1 {
		t.Fatalf("requests = %d", s.count())
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(302, "", "Location", "https://evil.example/steal")}}
	c, _ := newTestClient(t, s)
	_, err := c.GetBalances(context.Background())
	if asError(t, err).Status != 302 || s.count() != 1 {
		t.Fatalf("got %v after %d requests", err, s.count())
	}
}

func TestRedirectsAreNotFollowedWithCustomHTTPClient(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(307, "", "Location", "/elsewhere")}}
	c, _ := newTestClient(t, s, WithHTTPClient(&http.Client{}))
	_, err := c.GetBalances(context.Background())
	if asError(t, err).Status != 307 || s.count() != 1 {
		t.Fatalf("got %v after %d requests", err, s.count())
	}
}

func TestNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	c, err := NewClient(testKey, url)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.GetBalances(context.Background())
	e := asError(t, err)
	if e.Status != 0 || e.Code != "NETWORK_ERROR" || e.Err == nil {
		t.Fatalf("got %+v", e)
	}
}

func TestContextCancellation(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, `"pending"`)}}
	c, _ := newTestClient(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.GetPaymentStatus(ctx, "p-1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled in chain, got %v", err)
	}
}

func TestNonJSONSuccessIsSchemaError(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, "<html>ok</html>")}}
	c, _ := newTestClient(t, s)
	_, err := c.GetBalances(context.Background())
	if asError(t, err).Code != "SCHEMA_ERROR" {
		t.Fatal(err)
	}
}

func TestPayoutRequiresIdempotencyKey(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, "{}")}}
	c, _ := newTestClient(t, s)
	for _, key := range []string{"", "   "} {
		_, err := c.RequestPayout(context.Background(), PayoutParams{Amount: "10", IdempotencyKey: key})
		if asError(t, err).Code != "MISSING_IDEMPOTENCY_KEY" {
			t.Fatal(err)
		}
	}
	if s.count() != 0 {
		t.Fatalf("requests = %d", s.count())
	}
}

func TestRefundIsCheckedBeforeSending(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, "{}")}}
	c, _ := newTestClient(t, s)
	for _, tc := range []struct {
		params RefundParams
		code   string
	}{
		{RefundParams{Amount: "2.50", Reason: "Returned", IdempotencyKey: " "}, "MISSING_IDEMPOTENCY_KEY"},
		{RefundParams{Amount: "2,50", Reason: "Returned", IdempotencyKey: "r-1"}, "INVALID_REQUEST"},
		{RefundParams{Amount: "2.50", Reason: " ", IdempotencyKey: "r-1"}, "INVALID_REQUEST"},
	} {
		if _, err := c.RequestRefund(context.Background(), "p-1", tc.params); asError(t, err).Code != tc.code {
			t.Errorf("%+v: %v", tc.params, err)
		}
	}
	if s.count() != 0 {
		t.Fatalf("requests = %d", s.count())
	}
}

func TestChangeFeedWithoutCursorIsRefused(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){
		reply(200, `{"payments":[],"has_more":false,"complete_until":"2026-11-16T00:00:00Z"}`),
	}}
	c, _ := newTestClient(t, s)
	_, err := c.ListPaymentChanges(context.Background(), ListPaymentChangesParams{})
	if asError(t, err).Code != "SCHEMA_ERROR" {
		t.Fatal(err)
	}
}

func TestLinkUpdateSendsOnlyWhatWasSet(t *testing.T) {
	for _, tc := range []struct {
		params UpdatePaymentLinkParams
		want   string
	}{
		{UpdatePaymentLinkParams{IsActive: Bool(true)}, `{"is_active":true}`},
		{UpdatePaymentLinkParams{Description: String(""), AllowedCryptos: []string{}}, `{"allowed_cryptos":[],"description":""}`},
		{UpdatePaymentLinkParams{PresetAmountGHS: Float64(50), ClearPresetCryptoType: true}, `{"preset_amount_ghs":50,"preset_crypto_type":null}`},
	} {
		body, err := tc.params.body()
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(body); string(got) != tc.want {
			t.Errorf("body %s, want %s", got, tc.want)
		}
	}
	if _, err := (UpdatePaymentLinkParams{PresetAmountGHS: Float64(50), ClearPresetAmount: true}).body(); asError(t, err).Code != "INVALID_REQUEST" {
		t.Fatal(err)
	}
}

func TestPayoutKeyIsTrimmed(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, `{"status":"pending","settlement_method":"momo","message":"ok"}`)}}
	c, _ := newTestClient(t, s)
	if _, err := c.RequestPayout(context.Background(), PayoutParams{Amount: "10.50", IdempotencyKey: "  k-1  "}); err != nil {
		t.Fatal(err)
	}
	if got := s.first().Header.Get("Idempotency-Key"); got != "k-1" {
		t.Fatalf("key = %q", got)
	}
}

func TestInvalidAmountsAreRefusedBeforeSending(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, "{}")}}
	c, _ := newTestClient(t, s)
	for _, amount := range []Decimal{"", "10,50", "1e3", "NaN", " 10"} {
		_, err := c.CreatePayment(context.Background(), CreatePaymentParams{Amount: amount, CryptoType: "USDT_TRC20"})
		if asError(t, err).Code != "INVALID_REQUEST" {
			t.Fatalf("%q: %v", amount, err)
		}
	}
	if s.count() != 0 {
		t.Fatalf("requests = %d", s.count())
	}
}

func TestPathSegmentsAreEscaped(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, `"pending"`)}}
	c, _ := newTestClient(t, s)
	if _, err := c.GetPaymentStatus(context.Background(), "a/b?c"); err != nil {
		t.Fatal(err)
	}
	if got := s.first().URL.EscapedPath(); got != "/api/v1/payments/a%2Fb%3Fc/status" {
		t.Fatalf("path = %s", got)
	}
}

func TestStatusEndpointRejectsUnknownValues(t *testing.T) {
	s := &scripted{responses: []func(http.ResponseWriter){reply(200, `{"status":"pending"}`)}}
	c, _ := newTestClient(t, s)
	_, err := c.GetPaymentStatus(context.Background(), "p-1")
	if e := asError(t, err); e.Code != "INTERNAL_ERROR" || e.Status != 500 {
		t.Fatalf("got %+v", e)
	}
}

func TestBaseURLValidation(t *testing.T) {
	good := map[string]string{
		"https://api.dev.bitmomo.app":      "https://api.dev.bitmomo.app",
		"https://API.dev.bitmomo.app/":     "https://api.dev.bitmomo.app",
		"https://api.dev.bitmomo.app:8443": "https://api.dev.bitmomo.app:8443",
		"http://localhost:3000":            "http://localhost:3000",
		"http://127.0.0.1:3000/":           "http://127.0.0.1:3000",
		"http://[::1]:3000":                "http://[::1]:3000",
	}
	for in, want := range good {
		c, err := NewClient(testKey, in)
		if err != nil || c.BaseURL() != want {
			t.Errorf("%s: got %v, %v", in, c, err)
		}
	}
	for _, in := range []string{
		"", "api.dev.bitmomo.app", "http://api.dev.bitmomo.app", "https://user:pass@api.dev.bitmomo.app",
		"https://api.dev.bitmomo.app/api/v1", "https://api.dev.bitmomo.app?x=1", "https://api.dev.bitmomo.app#frag",
		"ftp://api.dev.bitmomo.app", "https://api.dev.bitmomo.app:notaport",
	} {
		if _, err := NewClient(testKey, in); err == nil {
			t.Errorf("%q: want error", in)
		}
	}
	if _, err := NewClient("", "https://api.dev.bitmomo.app"); err == nil {
		t.Error("empty api key accepted")
	}
}

func TestNewIdempotencyKey(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	a, b := NewIdempotencyKey(), NewIdempotencyKey()
	if !re.MatchString(a) || a == b {
		t.Fatalf("%s %s", a, b)
	}
}

func TestDeliveryDedupeCache(t *testing.T) {
	now := time.Unix(1000, 0)
	c := NewDeliveryDedupeCache(10 * time.Second)
	c.now = func() time.Time { return now }
	if c.Seen("d-1") || !c.Seen("d-1") || c.Seen("d-2") || c.Len() != 2 {
		t.Fatal("first-seen semantics broken")
	}
	now = now.Add(11 * time.Second)
	if c.Seen("d-1") {
		t.Fatal("entry did not expire")
	}

	// The work failed: the retry of that delivery counts as new, once.
	c.Forget("d-1")
	c.Forget("never-recorded")
	if c.Len() != 1 || c.Seen("d-1") || !c.Seen("d-1") {
		t.Fatal("a forgotten delivery was not new exactly once")
	}

	// The default outlasts the retries, which go on for about 24 hours.
	def := NewDeliveryDedupeCache(0)
	def.now = func() time.Time { return now }
	def.Seen("d-1")
	now = now.Add(47 * time.Hour)
	if !def.Seen("d-1") {
		t.Fatal("the default lifetime is too short")
	}

	big := NewDeliveryDedupeCache(time.Second)
	big.now = func() time.Time { return now }
	for i := 0; i < 1024; i++ {
		big.Seen(string(rune('a'+i%26)) + time.Duration(i).String())
	}
	now = now.Add(5 * time.Second)
	big.Seen("fresh")
	if big.Len() != 1 {
		t.Fatalf("len = %d", big.Len())
	}
}

func TestWebhookErrorMessage(t *testing.T) {
	_, err := VerifyWebhookEvent([]byte("{}"), "", VerifyWebhookOptions{})
	var verr *WebhookVerificationError
	if !errors.As(err, &verr) || verr.Reason != ReasonMissingSecret || err.Error() != "bitmomo: webhook rejected: missing-secret" {
		t.Fatalf("got %v", err)
	}
}
