# Changelog

## 0.2.0 — December 2026

- `CreatePayment` sends its idempotency key in the `Idempotency-Key` header,
  not in the deprecated request-body field. No code change is needed: keep
  setting `IdempotencyKey`, and retry with the same key. A payment first sent
  by v0.1.0 can be retried by v0.2.0 with its original key.
- `409 IDEMPOTENCY_KEY_IN_PROGRESS` arrives with `Retriable` set: wait, then
  send the same request with the same key. `IDEMPOTENCY_KEY_CONFLICT` stays
  final.
- Upgrade before the body field is retired: v0.1.0 sends its payment keys
  there.
- New: `ListPaymentChanges` reads payments in the order they last changed, from a
  cursor you save. Use it to recover when webhooks were missed.
- New: `ListPayments` accepts `Cursor` and returns `HasMore` and `NextCursor`;
  rows carry `UpdatedAt`. Page numbers keep working.
- New: `ListPayouts` and `GetPayout`; `ListDeliveries`, `GetDelivery`,
  `ReplayDelivery` and `SendTestEvent`;
  `CancelPayment`; `RequestRefund`,
  `ListRefundRequests` and `GetRefundRequest`;
  `UpdatePaymentLink` and
  `DeletePaymentLink`.
- Refund requests need an idempotency key and an exact amount. A person at
  BitMomo decides every refund.
- `GetBalances`: when a part of the balances cannot be read, the API answers
  an error with `Retriable` set instead of a balance of zero.
- New: `DeliveryDedupeCache.Forget`. `Seen` records a delivery before your work
  is done, so call `Forget` when that work fails: until now the retry was
  skipped as a duplicate and the event was lost. The default lifetime is now 48
  hours, because retries go on for about 24.
- Refund and payout events are sent now: `refund.requested`,
  `refund.completed`, `refund.failed`, `payout.settled`, `payout.failed` and
  `payout.needs_review`. Subscribe to the ones you need.

## 0.1.0 — 16 November 2026

First version of the Go SDK, installed with `go get go.bitmomo.app/merchant`
(package `bitmomo`).

- `Client` covering the merchant API: payments, payment status, payment list,
  payouts, rates, balances, webhook settings and secret rotation, and payment
  links. Every call takes a `context.Context`.
- `VerifyWebhookEvent` with versioned secrets, a freshness window and header
  cross-checks, plus a concurrency-safe delivery dedupe cache.
- Exact `Decimal` money, strict response checking, read retries on 429 and
  5xx, no automatic write retries, redirects refused. Standard library only.
- Verified against the shared BitMomo SDK fixtures used by the Node, Python
  and Rust SDKs.
