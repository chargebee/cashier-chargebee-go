package cashier

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/chargebee/chargebee-go/v4"
	"github.com/chargebee/chargebee-go/v4/webhook"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// WebhookReceived is the event dispatched for each webhook that Chargebee
// sends, after the package has handled it. Listen for it to handle more types
// of events, by decoding Payload into a type of the SDK's webhook package.
type WebhookReceived struct {
	Type    chargebee.EventType
	Payload json.RawMessage
}

// handleWebhook answers the events that Chargebee posts. Chargebee sends an
// event again when the answer isn't a 2xx, so only events that a retry could
// fix, or that are misconfigured, get an error.
func (c *Cashier) handleWebhook(r *web.Request) *web.Response {
	if c.config.Webhook.Username == "" || c.config.Webhook.Password == "" {
		slog.WarnContext(r, "Rejected a Chargebee webhook: set CASHIER_WEBHOOK_USERNAME and CASHIER_WEBHOOK_PASSWORD.")

		return web.Abort(http.StatusUnauthorized)
	}
	username, password, _ := r.BasicAuth()
	if !equal(username, c.config.Webhook.Username) || !equal(password, c.config.Webhook.Password) {
		return web.Abort(http.StatusUnauthorized)
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		return web.Fail(err)
	}
	eventType, err := webhook.ParseEventType(body)
	if err != nil {
		slog.WarnContext(r, "Rejected a Chargebee webhook.", "error", err)

		return web.Abort(http.StatusBadRequest)
	}

	handlers := map[chargebee.EventType]func(ctx context.Context, customerID string) error{
		chargebee.EventTypeCustomerChanged: c.updateFromCustomer,
		chargebee.EventTypeCustomerDeleted: c.unlinkCustomer,
	}
	if handle, ok := handlers[eventType]; ok {
		// Both events have the customer in the same place.
		var e webhook.CustomerChangedEvent
		if err := json.Unmarshal(body, &e); err != nil || e.Content == nil || e.Content.Customer == nil || e.Content.Customer.Id == "" {
			slog.WarnContext(r, "Rejected a Chargebee webhook without a customer.", "type", eventType, "event", e.Id, "error", err)

			return web.Abort(http.StatusBadRequest)
		}
		if err := handle(r, e.Content.Customer.Id); err != nil {
			return web.Fail(err)
		}
	}

	if err := event.Dispatch(r, WebhookReceived{Type: eventType, Payload: body}); err != nil {
		return web.Fail(err)
	}

	return web.Text("Webhook received")
}

// unlinkCustomer clears the chargebee_id of the models whose customer was
// deleted in Chargebee. The models themselves stay. Chargebee may send an event
// more than once, so it's fine if there are none left.
func unlinkCustomer[T any](ctx context.Context, id string) error {
	models, err := model.Query[T]().WhereEq("chargebee_id", id).Get(ctx)
	if err != nil {
		return err
	}
	for i := range models {
		if err := model.Update(ctx, &models[i], db.Values{"chargebee_id": nil}); err != nil && !db.IsNotFound(err) {
			return err
		}
	}
	slog.InfoContext(ctx, "Handled a customer deleted in Chargebee.", "customer", id, "models_unlinked", len(models))

	return nil
}

// equal compares in constant time, so a response's timing reveals nothing
// about the secret.
func equal(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))

	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}
