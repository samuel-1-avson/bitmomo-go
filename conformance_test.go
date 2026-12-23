package bitmomo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// conformanceDir finds the shared fixtures: BITMOMO_CONFORMANCE_DIR, then
// testdata/conformance (the published repository carries a copy there), then
// the monorepo's sdks/conformance.
func conformanceDir() string {
	if dir := os.Getenv("BITMOMO_CONFORMANCE_DIR"); dir != "" {
		return dir
	}
	local := filepath.Join("testdata", "conformance")
	if _, err := os.Stat(local); err == nil {
		return local
	}
	return filepath.Join("..", "conformance")
}

func loadFixture(t *testing.T, name string, out any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(conformanceDir(), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
}

type signatureCase struct {
	Name      string `json:"name"`
	Payload   string `json:"payload"`
	Secret    string `json:"secret"`
	Signature string `json:"signature"`
	Valid     bool   `json:"valid"`
}

type eventCase struct {
	Name      string `json:"name"`
	Body      string `json:"body"`
	Signature string `json:"signature"`
	Secrets   []struct {
		Version int    `json:"version"`
		Secret  string `json:"secret"`
	} `json:"secrets"`
	Timestamp     *string  `json:"timestamp"`
	KeyVersion    *string  `json:"key_version"`
	Now           string   `json:"now"`
	ToleranceSecs *float64 `json:"tolerance_secs"`
	Expected      struct {
		Valid    bool           `json:"valid"`
		Reason   string         `json:"reason"`
		Envelope map[string]any `json:"envelope"`
	} `json:"expected"`
}

type vectorFile struct {
	SignatureCases []signatureCase `json:"signature_cases"`
	EventCases     []eventCase     `json:"event_cases"`
}

func TestWebhookSignatureVectors(t *testing.T) {
	var v vectorFile
	loadFixture(t, "webhook-vectors.json", &v)
	for _, c := range v.SignatureCases {
		if got := VerifyWebhookSignature([]byte(c.Payload), c.Signature, c.Secret); got != c.Valid {
			t.Errorf("%s: got %v, want %v", c.Name, got, c.Valid)
		}
	}
}

func TestWebhookEventVectors(t *testing.T) {
	var v vectorFile
	loadFixture(t, "webhook-vectors.json", &v)
	if len(v.EventCases) == 0 {
		t.Fatal("no event cases")
	}
	for _, c := range v.EventCases {
		t.Run(c.Name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, c.Now)
			if err != nil {
				t.Fatal(err)
			}
			opts := VerifyWebhookOptions{Now: now}
			for _, s := range c.Secrets {
				opts.Secrets = append(opts.Secrets, WebhookSecret{Version: s.Version, Secret: s.Secret})
			}
			if c.Timestamp != nil {
				opts.Timestamp = *c.Timestamp
			}
			if c.KeyVersion != nil {
				opts.KeyVersion = *c.KeyVersion
			}
			if c.ToleranceSecs != nil {
				opts.Tolerance = time.Duration(*c.ToleranceSecs * float64(time.Second))
			}
			env, err := VerifyWebhookEvent([]byte(c.Body), c.Signature, opts)
			if !c.Expected.Valid {
				var verr *WebhookVerificationError
				if !errors.As(err, &verr) {
					t.Fatalf("want rejection %q, got envelope %+v err %v", c.Expected.Reason, env, err)
				}
				if string(verr.Reason) != c.Expected.Reason {
					t.Fatalf("reason %q, want %q", verr.Reason, c.Expected.Reason)
				}
				return
			}
			if err != nil {
				t.Fatalf("want valid, got %v", err)
			}
			var occurred any
			if env.OccurredAt != nil {
				occurred = *env.OccurredAt
			}
			got := map[string]any{
				"delivery_id": env.DeliveryID,
				"event":       env.Event,
				"attempt":     float64(env.Attempt),
				"sent_at":     env.SentAt,
				"occurred_at": occurred,
				"sequence":    float64(env.Sequence),
				"key_version": float64(env.KeyVersion),
			}
			if !reflect.DeepEqual(got, c.Expected.Envelope) {
				t.Fatalf("envelope %v, want %v", got, c.Expected.Envelope)
			}
		})
	}
}

type errorCase struct {
	Name     string  `json:"name"`
	Status   int     `json:"status"`
	Body     *string `json:"body"`
	Expected struct {
		Code      string  `json:"code"`
		Message   string  `json:"message"`
		RequestID *string `json:"request_id"`
		Retriable bool    `json:"retriable"`
	} `json:"expected"`
}

func TestErrorVectors(t *testing.T) {
	var f struct {
		Cases []errorCase `json:"cases"`
	}
	loadFixture(t, "errors.json", &f)
	for _, c := range f.Cases {
		body := ""
		if c.Body != nil {
			body = *c.Body
		}
		got := errorFromResponse(c.Status, body)
		wantID := ""
		if c.Expected.RequestID != nil {
			wantID = *c.Expected.RequestID
		}
		if got.Status != c.Status || got.Code != c.Expected.Code || got.Message != c.Expected.Message ||
			got.RequestID != wantID || got.Retriable != c.Expected.Retriable {
			t.Errorf("%s: got %+v, want %+v", c.Name, got, c.Expected)
		}
	}
}

type operationFixture struct {
	Name      string          `json:"name"`
	Operation string          `json:"operation"`
	Args      json.RawMessage `json:"args"`
	Request   struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Query   map[string]string `json:"query"`
		Headers map[string]string `json:"headers"`
		JSON    json.RawMessage   `json:"json"`
	} `json:"request"`
	Response struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	} `json:"response"`
	Expect      map[string]any `json:"expect"`
	ExpectError map[string]any `json:"expect_error"`
}

const testKey = "cp_00000000000000000000000000000000_test01"

func invoke(ctx context.Context, c *Client, op string, args json.RawMessage) (any, error) {
	var ids struct {
		PaymentID       string `json:"payment_id"`
		LinkID          string `json:"link_id"`
		RefundRequestID string `json:"refund_request_id"`
		PayoutID        string `json:"payout_id"`
		DeliveryID      string `json:"delivery_id"`
	}
	_ = json.Unmarshal(args, &ids)
	decode := func(v any) error { return json.Unmarshal(args, v) }
	switch op {
	case "create_payment":
		var input struct {
			CreatePaymentParams
			IdempotencyKey string `json:"idempotency_key"`
		}
		if err := decode(&input); err != nil {
			return nil, err
		}
		input.CreatePaymentParams.IdempotencyKey = input.IdempotencyKey
		return c.CreatePayment(ctx, input.CreatePaymentParams)
	case "get_payment":
		return c.GetPayment(ctx, ids.PaymentID)
	case "get_payment_status":
		return c.GetPaymentStatus(ctx, ids.PaymentID)
	case "list_payments":
		var p ListPaymentsParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.ListPayments(ctx, p)
	case "request_payout":
		var p PayoutParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.RequestPayout(ctx, p)
	case "get_rates":
		return c.GetRates(ctx)
	case "get_balances":
		return c.GetBalances(ctx)
	case "get_webhook_config":
		return c.GetWebhookConfig(ctx)
	case "update_webhook_config":
		var p UpdateWebhookConfigParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.UpdateWebhookConfig(ctx, p)
	case "rotate_webhook_secret":
		return c.RotateWebhookSecret(ctx)
	case "delete_webhook_config":
		return nil, c.DeleteWebhookConfig(ctx)
	case "create_payment_link":
		var p CreatePaymentLinkParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.CreatePaymentLink(ctx, p)
	case "list_payment_links":
		return c.ListPaymentLinks(ctx)
	case "get_payment_link":
		return c.GetPaymentLink(ctx, ids.LinkID)
	case "update_payment_link":
		var p UpdatePaymentLinkParams
		var raw map[string]json.RawMessage
		if err := errors.Join(decode(&p), decode(&raw)); err != nil {
			return nil, err
		}
		p.ClearPresetAmount = string(raw["preset_amount_ghs"]) == "null"
		p.ClearPresetCryptoType = string(raw["preset_crypto_type"]) == "null"
		return c.UpdatePaymentLink(ctx, ids.LinkID, p)
	case "delete_payment_link":
		return nil, c.DeletePaymentLink(ctx, ids.LinkID)
	case "list_payment_changes":
		var p ListPaymentChangesParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.ListPaymentChanges(ctx, p)
	case "cancel_payment":
		return c.CancelPayment(ctx, ids.PaymentID)
	case "request_refund":
		var p RefundParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.RequestRefund(ctx, ids.PaymentID, p)
	case "list_refund_requests":
		return c.ListRefundRequests(ctx, ids.PaymentID)
	case "get_refund_request":
		return c.GetRefundRequest(ctx, ids.RefundRequestID)
	case "list_payouts":
		var p ListPayoutsParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.ListPayouts(ctx, p)
	case "get_payout":
		return c.GetPayout(ctx, ids.PayoutID)
	case "list_deliveries":
		var p ListDeliveriesParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return c.ListDeliveries(ctx, p)
	case "get_delivery":
		return c.GetDelivery(ctx, ids.DeliveryID)
	case "replay_delivery":
		return c.ReplayDelivery(ctx, ids.DeliveryID)
	case "send_test_event":
		return c.SendTestEvent(ctx)
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

func lookup(value any, path string) (any, bool) {
	if path == "" {
		return value, true
	}
	for _, part := range strings.Split(path, ".") {
		switch v := value.(type) {
		case map[string]any:
			next, ok := v[part]
			if !ok {
				return nil, true
			}
			value = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i >= len(v) {
				return nil, false
			}
			value = v[i]
		default:
			return nil, false
		}
	}
	return value, true
}

func sameValue(actual, expected any) bool {
	if a, ok := actual.(json.Number); ok {
		e, ok := expected.(float64)
		if !ok {
			return false
		}
		f, err := a.Float64()
		return err == nil && f == e
	}
	return reflect.DeepEqual(actual, expected)
}

func TestSharedOperationFixtures(t *testing.T) {
	var f struct {
		Operations []operationFixture `json:"operations"`
	}
	loadFixture(t, "responses.json", &f)
	for _, fx := range f.Operations {
		t.Run(fx.Name, func(t *testing.T) {
			var mu sync.Mutex
			var seen *http.Request
			var seenBody []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				seen, seenBody = r.Clone(context.Background()), body
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(fx.Response.Status)
				_, _ = w.Write(fx.Response.Body)
			}))
			defer srv.Close()
			client, err := NewClient(testKey, srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			result, err := invoke(context.Background(), client, fx.Operation, fx.Args)
			mu.Lock()
			defer mu.Unlock()

			if seen == nil {
				t.Fatalf("no request sent (err %v)", err)
			}
			if seen.Method != fx.Request.Method || seen.URL.EscapedPath() != fx.Request.Path {
				t.Errorf("request %s %s, want %s %s", seen.Method, seen.URL.EscapedPath(), fx.Request.Method, fx.Request.Path)
			}
			gotQuery := map[string]string{}
			for k, v := range seen.URL.Query() {
				gotQuery[k] = v[0]
			}
			if !reflect.DeepEqual(gotQuery, fx.Request.Query) {
				t.Errorf("query %v, want %v", gotQuery, fx.Request.Query)
			}
			if seen.Header.Get("X-API-Key") != testKey || seen.Header.Get("User-Agent") != "bitmomo-go/"+Version {
				t.Errorf("auth headers %v", seen.Header)
			}
			for k, v := range fx.Request.Headers {
				if seen.Header.Get(k) != v {
					t.Errorf("header %s = %q, want %q", k, seen.Header.Get(k), v)
				}
			}
			if string(fx.Request.JSON) == "null" {
				if len(seenBody) != 0 {
					t.Errorf("unexpected body %s", seenBody)
				}
			} else {
				var got, want any
				if err := json.Unmarshal(seenBody, &got); err != nil {
					t.Fatalf("body %s: %v", seenBody, err)
				}
				_ = json.Unmarshal(fx.Request.JSON, &want)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("body %v, want %v", got, want)
				}
				if seen.Header.Get("Content-Type") != "application/json" {
					t.Errorf("content type %q", seen.Header.Get("Content-Type"))
				}
			}

			if fx.ExpectError != nil {
				var apiErr *Error
				if !errors.As(err, &apiErr) {
					t.Fatalf("want *Error, got %v", err)
				}
				got := map[string]any{"status": float64(apiErr.Status), "code": apiErr.Code, "retriable": apiErr.Retriable}
				for k, want := range fx.ExpectError {
					if !reflect.DeepEqual(got[k], want) {
						t.Errorf("error %s = %v, want %v (%v)", k, got[k], want, apiErr)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			dec := json.NewDecoder(strings.NewReader(string(encoded)))
			dec.UseNumber()
			var plain any
			if err := dec.Decode(&plain); err != nil {
				t.Fatal(err)
			}
			for path, want := range fx.Expect {
				got, ok := lookup(plain, path)
				if !ok || !sameValue(got, want) {
					t.Errorf("%s = %#v, want %#v", path, got, want)
				}
			}
		})
	}
}
