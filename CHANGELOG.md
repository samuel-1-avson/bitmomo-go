# Changelog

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
