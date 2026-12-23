package bitmomo

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// Decimal is an exact decimal amount such as "150.00". Money never passes
// through float64. Convert with your decimal library of choice, for example
// shopspring/decimal's NewFromString(string(d)).
type Decimal string

var decimalRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
var digitsRe = regexp.MustCompile(`^[0-9]+$`)

// String returns the decimal text.
func (d Decimal) String() string { return string(d) }

// Valid reports whether d is a plain decimal (digits, optional sign and fraction).
func (d Decimal) Valid() bool { return decimalRe.MatchString(string(d)) }

// UnmarshalJSON accepts only a JSON string holding a plain decimal.
func (d *Decimal) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("money must be a decimal string, got %s", data)
	}
	if !decimalRe.MatchString(s) {
		return fmt.Errorf("money must be a plain decimal, got %q", s)
	}
	*d = Decimal(s)
	return nil
}

// PaymentStatus is a payment's lifecycle state. See PaymentStatuses.
type PaymentStatus string

// The statuses a payment can have.
const (
	StatusCreated     PaymentStatus = "created"
	StatusLocked      PaymentStatus = "locked"
	StatusPending     PaymentStatus = "pending"
	StatusDetected    PaymentStatus = "detected"
	StatusConfirming  PaymentStatus = "confirming"
	StatusConfirmed   PaymentStatus = "confirmed"
	StatusSettling    PaymentStatus = "settling"
	StatusCompleted   PaymentStatus = "completed"
	StatusExpired     PaymentStatus = "expired"
	StatusFailed      PaymentStatus = "failed"
	StatusFlagged     PaymentStatus = "flagged"
	StatusNeedsReview PaymentStatus = "needs_review"
	StatusOrphaned    PaymentStatus = "orphaned"
	StatusCancelled   PaymentStatus = "cancelled"
)

// PaymentStatuses lists every known status, in lifecycle order.
var PaymentStatuses = []PaymentStatus{
	StatusCreated, StatusLocked, StatusPending, StatusDetected, StatusConfirming, StatusConfirmed,
	StatusSettling, StatusCompleted, StatusExpired, StatusFailed, StatusFlagged, StatusNeedsReview,
	StatusOrphaned, StatusCancelled,
}

func knownStatus(s string) bool {
	for _, status := range PaymentStatuses {
		if string(status) == s {
			return true
		}
	}
	return false
}

// validator is implemented by response models that check required fields after decoding.
type validator interface{ validate() error }

type required struct {
	model  string
	failed string
}

func (r *required) str(name, value string) {
	if r.failed == "" && value == "" {
		r.failed = name
	}
}

func (r *required) dec(name string, value Decimal) { r.str(name, string(value)) }

func (r *required) err() error {
	if r.failed == "" {
		return nil
	}
	return fmt.Errorf("%s.%s is required", r.model, r.failed)
}

// CreatedPayment is returned by CreatePayment. Show QRCodeData (or
// DepositAddress and CryptoAmount) to the customer.
type CreatedPayment struct {
	ID               string        `json:"id"`
	Environment      string        `json:"environment"`
	SessionCode      string        `json:"session_code"`
	Status           PaymentStatus `json:"status"`
	AmountGHS        Decimal       `json:"amount_ghs"`
	CryptoType       string        `json:"crypto_type"`
	CryptoAmount     Decimal       `json:"crypto_amount"`
	LockedRate       Decimal       `json:"locked_rate"`
	DepositAddress   string        `json:"deposit_address"`
	ChainType        string        `json:"chain_type"`
	Network          string        `json:"network"`
	QRCodeData       string        `json:"qr_code_data"`
	ExpiresAt        string        `json:"expires_at"`
	ExpiresInSeconds int           `json:"expires_in_seconds"`
	MerchantID       string        `json:"merchant_id"`
	CreatedAt        string        `json:"created_at"`
	QuoteID          string        `json:"quote_id"`
	RateLockedAt     string        `json:"rate_locked_at"`
	RateExpiresAt    string        `json:"rate_expires_at"`
	TokenContract    *string       `json:"token_contract"`
	TokenDecimals    int           `json:"token_decimals"`
}

func (p *CreatedPayment) validate() error {
	r := required{model: "CreatedPayment"}
	r.str("id", p.ID)
	r.str("environment", p.Environment)
	r.str("session_code", p.SessionCode)
	r.str("status", string(p.Status))
	r.dec("amount_ghs", p.AmountGHS)
	r.str("crypto_type", p.CryptoType)
	r.dec("crypto_amount", p.CryptoAmount)
	r.dec("locked_rate", p.LockedRate)
	r.str("deposit_address", p.DepositAddress)
	r.str("merchant_id", p.MerchantID)
	return r.err()
}

// PaymentEconomics is what the payment was worth once received, and what the merchant keeps.
type PaymentEconomics struct {
	PolicyVersion       string  `json:"policy_version"`
	InvoiceGHS          Decimal `json:"invoice_ghs"`
	ReceivedValueGHS    Decimal `json:"received_value_ghs"`
	RecognizedGrossGHS  Decimal `json:"recognized_gross_ghs"`
	MerchantDiscountGHS Decimal `json:"merchant_discount_ghs"`
	SurplusGHS          Decimal `json:"surplus_ghs"`
	FeeGHS              Decimal `json:"fee_ghs"`
	MerchantNetGHS      Decimal `json:"merchant_net_ghs"`
	DiscountAuthority   *string `json:"discount_authority"`
	ApprovedBy          *string `json:"approved_by"`
	ApprovalReason      *string `json:"approval_reason"`
}

func (e *PaymentEconomics) validate() error {
	r := required{model: "PaymentEconomics"}
	r.str("policy_version", e.PolicyVersion)
	r.dec("invoice_ghs", e.InvoiceGHS)
	r.dec("received_value_ghs", e.ReceivedValueGHS)
	r.dec("recognized_gross_ghs", e.RecognizedGrossGHS)
	r.dec("merchant_discount_ghs", e.MerchantDiscountGHS)
	r.dec("surplus_ghs", e.SurplusGHS)
	r.dec("fee_ghs", e.FeeGHS)
	r.dec("merchant_net_ghs", e.MerchantNetGHS)
	return r.err()
}

// PaymentPricingTerms are the quote terms locked when the payment was created.
type PaymentPricingTerms struct {
	PolicyVersion string  `json:"policy_version"`
	InvoiceGHS    Decimal `json:"invoice_ghs"`
	LockedRate    Decimal `json:"locked_rate"`
	FeePercent    Decimal `json:"fee_percent"`
	SpreadBps     int     `json:"spread_bps"`
}

func (t *PaymentPricingTerms) validate() error {
	r := required{model: "PaymentPricingTerms"}
	r.dec("invoice_ghs", t.InvoiceGHS)
	r.dec("locked_rate", t.LockedRate)
	r.dec("fee_percent", t.FeePercent)
	return r.err()
}

// PaymentOrderTerms echo the merchant's order details.
type PaymentOrderTerms struct {
	OrderID     *string `json:"order_id"`
	Description *string `json:"description"`
	RedirectURL *string `json:"redirect_url"`
}

// PayoutView is the plain-language payout state for a payment.
type PayoutView struct {
	Tone             string  `json:"tone"`
	Headline         string  `json:"headline"`
	Detail           string  `json:"detail"`
	SettlementID     *string `json:"settlement_id"`
	SettlementStatus *string `json:"settlement_status"`
	SettlementMethod *string `json:"settlement_method"`
	SupportContact   *string `json:"support_contact"`
}

// Payment is the full payment returned by GetPayment.
type Payment struct {
	ID                    string               `json:"id"`
	Environment           string               `json:"environment"`
	MerchantID            string               `json:"merchant_id"`
	SessionCode           string               `json:"session_code"`
	Status                PaymentStatus        `json:"status"`
	AmountGHS             Decimal              `json:"amount_ghs"`
	CryptoAmount          Decimal              `json:"crypto_amount"`
	LockedRate            Decimal              `json:"locked_rate"`
	FiatCurrency          *string              `json:"fiat_currency"`
	CryptoType            *string              `json:"crypto_type"`
	ChainType             *string              `json:"chain_type"`
	Network               *string              `json:"network"`
	DepositAddress        *string              `json:"deposit_address"`
	QRCodeData            *string              `json:"qr_code_data"`
	TokenContract         *string              `json:"token_contract"`
	TokenDecimals         *int                 `json:"token_decimals"`
	QuoteID               *string              `json:"quote_id"`
	RateLockedAt          *string              `json:"rate_locked_at"`
	RateExpiresAt         *string              `json:"rate_expires_at"`
	RiskStatus            *string              `json:"risk_status"`
	TxHash                *string              `json:"tx_hash"`
	ConfirmationsRequired *int                 `json:"confirmations_required"`
	ConfirmationsReceived *int                 `json:"confirmations_received"`
	Description           *string              `json:"description"`
	Metadata              map[string]any       `json:"metadata"`
	CreatedAt             *string              `json:"created_at"`
	UpdatedAt             *string              `json:"updated_at"`
	CompletedAt           *string              `json:"completed_at"`
	ExpiresAt             *string              `json:"expires_at"`
	Economics             *PaymentEconomics    `json:"economics"`
	PricingTerms          *PaymentPricingTerms `json:"pricing_terms"`
	OrderTerms            *PaymentOrderTerms   `json:"order_terms"`
	Payout                *PayoutView          `json:"payout"`
}

func (p *Payment) validate() error {
	r := required{model: "Payment"}
	r.str("id", p.ID)
	r.str("environment", p.Environment)
	r.str("merchant_id", p.MerchantID)
	r.str("session_code", p.SessionCode)
	r.str("status", string(p.Status))
	r.dec("amount_ghs", p.AmountGHS)
	r.dec("crypto_amount", p.CryptoAmount)
	r.dec("locked_rate", p.LockedRate)
	if err := r.err(); err != nil {
		return err
	}
	if p.Economics != nil {
		if err := p.Economics.validate(); err != nil {
			return err
		}
	}
	if p.PricingTerms != nil {
		return p.PricingTerms.validate()
	}
	return nil
}

// PaymentSummary is one row of ListPayments.
type PaymentSummary struct {
	ID             string        `json:"id"`
	Environment    string        `json:"environment"`
	MerchantID     string        `json:"merchant_id"`
	Status         PaymentStatus `json:"status"`
	AmountFiat     Decimal       `json:"amount_fiat"`
	Currency       string        `json:"currency"`
	CryptoAmount   Decimal       `json:"crypto_amount"`
	CryptoType     string        `json:"crypto_type"`
	DepositAddress string        `json:"deposit_address"`
	RateLocked     Decimal       `json:"rate_locked"`
	CreatedAt      string        `json:"created_at"`

	// RecognizedAmountFiat is the sale credited before fees; nil until the payment has an outcome.
	RecognizedAmountFiat *Decimal `json:"recognized_amount_fiat"`

	// UpdatedAt is when the payment last changed. Nil only from an API older than this SDK.
	UpdatedAt *string `json:"updated_at"`
}

func validateSummaries(model string, payments []PaymentSummary) error {
	for i := range payments {
		p := &payments[i]
		r := required{model: fmt.Sprintf("%s.payments[%d]", model, i)}
		r.str("id", p.ID)
		r.str("status", string(p.Status))
		r.dec("amount_fiat", p.AmountFiat)
		r.dec("crypto_amount", p.CryptoAmount)
		r.dec("rate_locked", p.RateLocked)
		if err := r.err(); err != nil {
			return err
		}
	}
	return nil
}

// PaymentList is a page of payments, newest first.
type PaymentList struct {
	Payments   []PaymentSummary `json:"payments"`
	Total      int              `json:"total"`
	Page       int              `json:"page"`
	Limit      int              `json:"limit"`
	TotalPages int              `json:"total_pages"`

	// HasMore is nil only from an API older than this SDK.
	HasMore *bool `json:"has_more"`
	// NextCursor goes in ListPaymentsParams.Cursor for the next page. Nil on the last page.
	NextCursor *string `json:"next_cursor"`
}

func (l *PaymentList) validate() error { return validateSummaries("PaymentList", l.Payments) }

// PaymentChanges is one page of the payment change feed, oldest change first.
// Apply every row as the payment's current state. Save NextCursor in the same
// transaction and continue from it, now or after an outage.
type PaymentChanges struct {
	Payments   []PaymentSummary `json:"payments"`
	HasMore    bool             `json:"has_more"`
	NextCursor string           `json:"next_cursor"`

	// CompleteUntil: changes up to this time are in the feed. Newer ones appear within two minutes.
	CompleteUntil string `json:"complete_until"`
}

func (c *PaymentChanges) validate() error {
	r := required{model: "PaymentChanges"}
	r.str("next_cursor", c.NextCursor)
	r.str("complete_until", c.CompleteUntil)
	if err := r.err(); err != nil {
		return err
	}
	return validateSummaries("PaymentChanges", c.Payments)
}

// CancelledPayment is returned by CancelPayment.
type CancelledPayment struct {
	ID          string        `json:"id"`
	Environment string        `json:"environment"`
	Status      PaymentStatus `json:"status"`
	UpdatedAt   string        `json:"updated_at"`
}

func (p *CancelledPayment) validate() error {
	r := required{model: "CancelledPayment"}
	r.str("id", p.ID)
	r.str("status", string(p.Status))
	return r.err()
}

// RefundRequest is a refund you asked for. A person at BitMomo decides it.
type RefundRequest struct {
	ID        string  `json:"id"`
	PaymentID string  `json:"payment_id"`
	Amount    Decimal `json:"amount"`
	Currency  string  `json:"currency"`
	// Destination is the address that sent the payment. It cannot be chosen.
	Destination string `json:"destination"`
	Reason      string `json:"reason"`
	// Status is "requested" until a decision and "rejected" if refused. After
	// approval it follows the refund: "pending", "processing", "included",
	// "completed", "failed" or "reverted".
	Status string `json:"status"`
	// Simulated is true when no chain transaction is made.
	Simulated bool    `json:"simulated"`
	CreatedAt string  `json:"created_at"`
	TxHash    *string `json:"tx_hash"`
	DecidedAt *string `json:"decided_at"`
}

func (q *RefundRequest) validate() error {
	r := required{model: "RefundRequest"}
	r.str("id", q.ID)
	r.str("payment_id", q.PaymentID)
	r.dec("amount", q.Amount)
	r.str("destination", q.Destination)
	r.str("status", q.Status)
	return r.err()
}

type refundRequests struct {
	RefundRequests []RefundRequest `json:"refund_requests"`
}

func (l *refundRequests) validate() error {
	for i := range l.RefundRequests {
		if err := l.RefundRequests[i].validate(); err != nil {
			return err
		}
	}
	return nil
}

// PayoutResponse is returned by RequestPayout. Replayed is true when the
// idempotency key was used before and the original payout was returned.
type PayoutResponse struct {
	Status           string           `json:"status"`
	SettlementMethod string           `json:"settlement_method"`
	Message          string           `json:"message"`
	Replayed         *bool            `json:"replayed"`
	ID               *string          `json:"id"`
	Amount           *Decimal         `json:"amount"`
	Currency         *string          `json:"currency"`
	CreatedAt        *string          `json:"created_at"`
	Settlements      []map[string]any `json:"settlements"`
	FillID           *string          `json:"fill_id"`
}

func (p *PayoutResponse) validate() error {
	r := required{model: "PayoutResponse"}
	r.str("status", p.Status)
	r.str("settlement_method", p.SettlementMethod)
	return r.err()
}

// Payout is one payout. A hybrid payout has no amounts of its own: its parts
// are in Legs.
type Payout struct {
	ID string `json:"id"`
	// Status is "pending", "processing", "needs_review", "completed", "failed" or "reversed".
	Status string `json:"status"`
	// Simulated is true when the payout simulator handled it.
	Simulated bool `json:"simulated"`
	// Origin is "manual" for a payout you requested and "auto" for one made from a completed payment.
	Origin           string   `json:"origin"`
	CreatedAt        string   `json:"created_at"`
	UpdatedAt        string   `json:"updated_at"`
	Amount           *Decimal `json:"amount"`
	Fee              *Decimal `json:"fee"`
	NetAmount        *Decimal `json:"net_amount"`
	Currency         *string  `json:"currency"`
	SettlementMethod *string  `json:"settlement_method"`
	PaymentID        *string  `json:"payment_id"`
	FillID           *string  `json:"fill_id"`
	TxHash           *string  `json:"tx_hash"`
	CryptoType       *string  `json:"crypto_type"`
	// HoldReasonCode says why it is not paid yet. New codes can be added; treat an unknown one as waiting.
	HoldReasonCode *string  `json:"hold_reason_code"`
	HoldReason     *string  `json:"hold_reason"`
	CompletedAt    *string  `json:"completed_at"`
	Legs           []Payout `json:"legs"`
}

func (p *Payout) validate() error {
	r := required{model: "Payout"}
	r.str("id", p.ID)
	r.str("status", p.Status)
	r.str("created_at", p.CreatedAt)
	if err := r.err(); err != nil {
		return err
	}
	for i := range p.Legs {
		if err := p.Legs[i].validate(); err != nil {
			return err
		}
	}
	return nil
}

// PayoutList is a page of payouts, newest first. NextCursor is nil on the last page.
type PayoutList struct {
	Payouts    []Payout `json:"payouts"`
	HasMore    bool     `json:"has_more"`
	NextCursor *string  `json:"next_cursor"`
}

func (l *PayoutList) validate() error {
	for i := range l.Payouts {
		if err := l.Payouts[i].validate(); err != nil {
			return err
		}
	}
	return nil
}

// ExchangeRate is one crypto-to-fiat rate from GetRates.
type ExchangeRate struct {
	CryptoType   string  `json:"crypto_type"`
	FiatCurrency string  `json:"fiat_currency"`
	Rate         Decimal `json:"rate"`
}

// AssetBalance is the balance of one asset.
type AssetBalance struct {
	Currency  string  `json:"currency"`
	Cleared   Decimal `json:"cleared"`
	Reserved  Decimal `json:"reserved"`
	Available Decimal `json:"available"`
}

// UnallocatedBucket counts deposits that could not be matched to a payment,
// in the asset's smallest unit.
type UnallocatedBucket struct {
	Asset               string `json:"asset"`
	Count               int    `json:"count"`
	TotalAmountSmallest string `json:"total_amount_smallest"`
}

// UnallocatedBuckets groups unmatched deposits.
type UnallocatedBuckets struct {
	Dust   []UnallocatedBucket `json:"dust"`
	Excess []UnallocatedBucket `json:"excess"`
}

// Balances is returned by GetBalances. Use the *Exact decimals; the float
// fields are for display only.
type Balances struct {
	MerchantID           string              `json:"merchant_id"`
	Environment          string              `json:"environment"`
	SettlementPreference string              `json:"settlement_preference"`
	GHSAvailableExact    Decimal             `json:"ghs_available_exact"`
	GHSClearedExact      Decimal             `json:"ghs_cleared_exact"`
	GHSReservedExact     Decimal             `json:"ghs_reserved_exact"`
	USDTTreasuryExact    Decimal             `json:"usdt_treasury_exact"`
	USDTAvailableExact   Decimal             `json:"usdt_available_exact"`
	USDTClearedExact     Decimal             `json:"usdt_cleared_exact"`
	USDTReservedExact    Decimal             `json:"usdt_reserved_exact"`
	GHSAvailable         *float64            `json:"ghs_available"`
	GHSCleared           *float64            `json:"ghs_cleared"`
	GHSReserved          *float64            `json:"ghs_reserved"`
	USDTTreasury         *float64            `json:"usdt_treasury"`
	USDTAvailable        *float64            `json:"usdt_available"`
	USDTCleared          *float64            `json:"usdt_cleared"`
	USDTReserved         *float64            `json:"usdt_reserved"`
	Currencies           map[string]Decimal  `json:"currencies"`
	AssetBalances        []AssetBalance      `json:"asset_balances"`
	UnallocatedBuckets   *UnallocatedBuckets `json:"unallocated_buckets"`
}

func (b *Balances) validate() error {
	r := required{model: "Balances"}
	r.str("merchant_id", b.MerchantID)
	r.str("environment", b.Environment)
	r.dec("ghs_available_exact", b.GHSAvailableExact)
	r.dec("ghs_cleared_exact", b.GHSClearedExact)
	r.dec("ghs_reserved_exact", b.GHSReservedExact)
	r.dec("usdt_treasury_exact", b.USDTTreasuryExact)
	r.dec("usdt_available_exact", b.USDTAvailableExact)
	r.dec("usdt_cleared_exact", b.USDTClearedExact)
	r.dec("usdt_reserved_exact", b.USDTReservedExact)
	for i, asset := range b.AssetBalances {
		r.dec(fmt.Sprintf("asset_balances[%d].available", i), asset.Available)
	}
	if b.UnallocatedBuckets != nil {
		for _, bucket := range append(append([]UnallocatedBucket{}, b.UnallocatedBuckets.Dust...), b.UnallocatedBuckets.Excess...) {
			if !digitsRe.MatchString(bucket.TotalAmountSmallest) {
				return fmt.Errorf("Balances.unallocated_buckets total_amount_smallest must be digits, got %q", bucket.TotalAmountSmallest)
			}
		}
	}
	return r.err()
}

// WebhookEndpoint is one configured webhook.
type WebhookEndpoint struct {
	ID            string   `json:"id"`
	URL           string   `json:"url"`
	Events        []string `json:"events"`
	Enabled       bool     `json:"enabled"`
	SecretVersion int      `json:"secret_version"`
	Sequence      int      `json:"sequence"`
}

// WebhookConfig holds the webhook settings. Secret is only set right after
// the secret was created; store it then.
type WebhookConfig struct {
	URL           string            `json:"url"`
	Events        []string          `json:"events"`
	Enabled       bool              `json:"enabled"`
	Secret        *string           `json:"secret"`
	SecretVersion *int              `json:"secret_version"`
	Webhooks      []WebhookEndpoint `json:"webhooks"`
	Message       *string           `json:"message"`
}

// RotatedWebhookSecret is returned by RotateWebhookSecret. The new secret is
// shown once; the previous one keeps working for PreviousSecretGraceHours.
type RotatedWebhookSecret struct {
	Message                  string `json:"message"`
	WebhookID                string `json:"webhook_id"`
	Secret                   string `json:"secret"`
	SecretVersion            int    `json:"secret_version"`
	PreviousSecretGraceHours int    `json:"previous_secret_grace_hours"`
}

func (s *RotatedWebhookSecret) validate() error {
	r := required{model: "RotatedWebhookSecret"}
	r.str("webhook_id", s.WebhookID)
	r.str("secret", s.Secret)
	return r.err()
}

// WebhookDelivery is one webhook delivery. ID is the delivery id your endpoint
// received; it stays the same for every retry and replay.
type WebhookDelivery struct {
	ID        string `json:"id"`
	WebhookID string `json:"webhook_id"`
	Event     string `json:"event"`
	// Status is "pending", "retrying", "delivered" or "failed".
	Status     string  `json:"status"`
	Attempts   int     `json:"attempts"`
	Replayable bool    `json:"replayable"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
	PaymentID  *string `json:"payment_id"`
	// ResponseCode is the HTTP status of the last attempt; nil when there was no answer.
	ResponseCode  *int    `json:"response_code"`
	FailureReason *string `json:"failure_reason"`
	NextAttemptAt *string `json:"next_attempt_at"`
	DeliveredAt   *string `json:"delivered_at"`
	FailedAt      *string `json:"failed_at"`
}

func (d *WebhookDelivery) validate() error {
	r := required{model: "WebhookDelivery"}
	r.str("id", d.ID)
	r.str("webhook_id", d.WebhookID)
	r.str("event", d.Event)
	r.str("status", d.Status)
	return r.err()
}

// WebhookDeliveryList is a page of deliveries, newest first. NextCursor is nil on the last page.
type WebhookDeliveryList struct {
	Deliveries []WebhookDelivery `json:"deliveries"`
	HasMore    bool              `json:"has_more"`
	NextCursor *string           `json:"next_cursor"`
}

func (l *WebhookDeliveryList) validate() error {
	for i := range l.Deliveries {
		if err := l.Deliveries[i].validate(); err != nil {
			return err
		}
	}
	return nil
}

// PaymentLink is a reusable link customers can pay through.
type PaymentLink struct {
	ID                  string   `json:"id"`
	MerchantID          string   `json:"merchant_id"`
	Name                string   `json:"name"`
	IsActive            bool     `json:"is_active"`
	CreatedAt           string   `json:"created_at"`
	Slug                *string  `json:"slug"`
	PresetAmountGHS     *float64 `json:"preset_amount_ghs"`
	PresetCryptoType    *string  `json:"preset_crypto_type"`
	AllowedCryptos      []string `json:"allowed_cryptos"`
	Description         *string  `json:"description"`
	NoteForCustomer     *string  `json:"note_for_customer"`
	LinkViews           *int     `json:"link_views"`
	LinkPayments        *int     `json:"link_payments"`
	TotalAmountReceived *float64 `json:"total_amount_received"`
	StatisticsScope     *string  `json:"statistics_scope"`
	LastPaymentAt       *string  `json:"last_payment_at"`
	UpdatedAt           *string  `json:"updated_at"`
}

func (l *PaymentLink) validate() error {
	r := required{model: "PaymentLink"}
	r.str("id", l.ID)
	r.str("merchant_id", l.MerchantID)
	r.str("name", l.Name)
	return r.err()
}

type paymentLinks struct {
	PaymentLinks []PaymentLink `json:"payment_links"`
}

func (l *paymentLinks) validate() error {
	for i := range l.PaymentLinks {
		if err := l.PaymentLinks[i].validate(); err != nil {
			return err
		}
	}
	return nil
}
