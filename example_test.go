package bitmomo_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	bitmomo "go.bitmomo.app/merchant"
)

func ExampleClient_CreatePayment() {
	client, err := bitmomo.NewClient(os.Getenv("BITMOMO_API_KEY"), "https://api.dev.bitmomo.app")
	if err != nil {
		log.Fatal(err)
	}
	payment, err := client.CreatePayment(context.Background(), bitmomo.CreatePaymentParams{
		Amount:         "150.00",
		CryptoType:     "USDT_TRC20",
		OrderID:        "order-1001",
		IdempotencyKey: "order-1001",
	})
	var apiErr *bitmomo.Error
	if errors.As(err, &apiErr) {
		log.Fatalf("payment refused: %s (%s), retriable=%v", apiErr.Message, apiErr.Code, apiErr.Retriable)
	}
	fmt.Println(payment.DepositAddress, payment.CryptoAmount, payment.QRCodeData)
}

func ExampleVerifyWebhookEvent() {
	secret := os.Getenv("BITMOMO_WEBHOOK_SECRET")
	dedupe := bitmomo.NewDeliveryDedupeCache(0)

	http.HandleFunc("/bitmomo/webhooks", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}
		env, err := bitmomo.VerifyWebhookEvent(body, r.Header.Get("X-Webhook-Signature"), bitmomo.VerifyWebhookOptions{
			Secrets:    []bitmomo.WebhookSecret{{Version: 1, Secret: secret}},
			Timestamp:  r.Header.Get("X-Webhook-Timestamp"),
			KeyVersion: r.Header.Get("X-Webhook-Key-Version"),
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if dedupe.Seen(env.DeliveryID) {
			w.WriteHeader(http.StatusOK) // already handled
			return
		}
		var event struct {
			Event     string `json:"event"`
			PaymentID string `json:"payment_id"`
			Status    string `json:"status"`
		}
		if err := json.Unmarshal(body, &event); err != nil {
			dedupe.Forget(env.DeliveryID) // your work failed: let the retry through
			http.Error(w, "not processed", http.StatusInternalServerError)
			return
		}
		fmt.Println(event.Event, event.PaymentID, event.Status)
		w.WriteHeader(http.StatusOK)
	})
}
