# BitMomo Go SDK

Accept crypto payments in your Go application and verify BitMomo webhooks.
Standard library only, `context` everywhere, exact decimal money.

> **Test money only.** BitMomo currently runs on test networks. Live API keys
> are disabled, so nothing you do with this SDK moves real money.

Guides and the API reference: https://docs.bitmomo.app

## Install

```bash
go get go.bitmomo.app/merchant
```

Go 1.22 or newer. The package is named `bitmomo`; import it as shown below.

## Create a payment

```go
import bitmomo "go.bitmomo.app/merchant"

client, err := bitmomo.NewClient(os.Getenv("BITMOMO_API_KEY"), "https://api.dev.bitmomo.app")
if err != nil {
	log.Fatal(err)
}
payment, err := client.CreatePayment(ctx, bitmomo.CreatePaymentParams{
	Amount:         "150.00",     // GHS, as an exact decimal
	CryptoType:     "USDT_TRC20",
	OrderID:        "order-1001",
	IdempotencyKey: "order-1001", // reuse the same key if you retry
})
fmt.Println(payment.DepositAddress, payment.CryptoAmount, payment.QRCodeData)
```

Show the customer `QRCodeData` (or `DepositAddress` and `CryptoAmount`). Then
wait for the webhook, or poll with `GetPaymentStatus` and `GetPayment`.

## Verify webhooks

Verify the **raw** request body. Keep both secrets during the 24 hours after
you rotate.

```go
body, _ := io.ReadAll(r.Body)
env, err := bitmomo.VerifyWebhookEvent(body, r.Header.Get("X-Webhook-Signature"), bitmomo.VerifyWebhookOptions{
	Secrets:    []bitmomo.WebhookSecret{{Version: 1, Secret: secret}},
	Timestamp:  r.Header.Get("X-Webhook-Timestamp"),
	KeyVersion: r.Header.Get("X-Webhook-Key-Version"),
})
if err != nil {
	http.Error(w, err.Error(), http.StatusBadRequest) // err is a *bitmomo.WebhookVerificationError
	return
}
if dedupe.Seen(env.DeliveryID) { // dedupe := bitmomo.NewDeliveryDedupeCache(0)
	w.WriteHeader(http.StatusOK)  // already handled
	return
}
```

Deliveries arrive at least once. Store processed delivery IDs durably if a
duplicate would cause a second effect.

## Everything the client can do

| Method | API |
|---|---|
| `CreatePayment` | `POST /api/v1/gateway/payments` |
| `GetPayment` | `GET /api/v1/gateway/payments/{id}` |
| `GetPaymentStatus` | `GET /api/v1/payments/{id}/status` |
| `ListPayments` | `GET /api/v1/gateway/payments` |
| `RequestPayout` | `POST /api/v1/gateway/payouts` |
| `GetRates` | `GET /api/v1/rates` |
| `GetBalances` | `GET /api/v1/gateway/balances` |
| `GetWebhookConfig` | `GET /api/v1/gateway/webhooks/config` |
| `UpdateWebhookConfig` | `PUT /api/v1/gateway/webhooks/config` |
| `RotateWebhookSecret` | `POST /api/v1/gateway/webhooks/config/rotate` |
| `DeleteWebhookConfig` | `DELETE /api/v1/gateway/webhooks/config` |
| `CreatePaymentLink` | `POST /api/v1/gateway/payment-links` |
| `ListPaymentLinks` | `GET /api/v1/gateway/payment-links` |
| `GetPaymentLink` | `GET /api/v1/gateway/payment-links/{id}` |

Each API key carries scopes. A key without the right scope gets an error with
status 403.

## Errors and retries

Every API failure is a `*bitmomo.Error` (use `errors.As`) with `Status`,
`Code`, `Message`, `RequestID` and `Retriable`. `Status` is 0 when no response
arrived (`NETWORK_ERROR`, which wraps the cause, including context
cancellation) or the response broke the contract (`SCHEMA_ERROR`).

- Reads retry automatically on 429 and 5xx, twice by default
  (`WithMaxRetries`), honouring `Retry-After` up to 60 seconds.
- Writes are never retried for you. Retry with the same idempotency key;
  `RequestPayout` refuses to send without one.
- Redirects are refused, so your API key is never sent to another host.
- The base URL must be an HTTPS origin (plain HTTP only for localhost).

## Money

Money is `bitmomo.Decimal`, a string holding an exact decimal such as
`"150.00"`. It never passes through `float64`. Convert it with your decimal
library, for example `decimal.NewFromString(string(d))` from
`shopspring/decimal`. The `float64` fields on `Balances` are for display only;
use the `*Exact` fields for arithmetic.

## License

MIT
