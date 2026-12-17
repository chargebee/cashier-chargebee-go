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

	// A malformed body leaves the ID empty.
	var e struct {
		Content struct {
			Customer, Subscription struct{ ID string }
		}
	}
	_ = json.Unmarshal(body, &e)
	var handle func(ctx context.Context, id string) error
	var id string
	switch eventType {
	case chargebee.EventTypeCustomerChanged:
		handle, id = c.updateFromCustomer, e.Content.Customer.ID
	case chargebee.EventTypeCustomerDeleted:
		handle, id = c.unlinkCustomer, e.Content.Customer.ID
	case chargebee.EventTypeSubscriptionCreated, chargebee.EventTypeSubscriptionCreatedWithBackdating,
		chargebee.EventTypeSubscriptionStarted,
		chargebee.EventTypeSubscriptionActivated, chargebee.EventTypeSubscriptionActivatedWithBackdating,
		chargebee.EventTypeSubscriptionChanged, chargebee.EventTypeSubscriptionChangedWithBackdating,
		chargebee.EventTypeSubscriptionRampApplied,
		chargebee.EventTypeSubscriptionTrialExtended,
		chargebee.EventTypeSubscriptionRenewed,
		chargebee.EventTypeSubscriptionPaused, chargebee.EventTypeSubscriptionResumed,
		chargebee.EventTypeSubscriptionCancellationScheduled, chargebee.EventTypeSubscriptionScheduledCancellationRemoved,
		chargebee.EventTypeSubscriptionCancelled, chargebee.EventTypeSubscriptionCanceledWithBackdating,
		chargebee.EventTypeSubscriptionReactivated, chargebee.EventTypeSubscriptionReactivatedWithBackdating:
		handle, id = c.saveSubscription, e.Content.Subscription.ID
	case chargebee.EventTypeSubscriptionDeleted:
		handle, id = cancelDeletedSubscription, e.Content.Subscription.ID
	}
	if handle != nil {
		if id == "" {
			slog.WarnContext(r, "Rejected a Chargebee webhook without the customer or subscription that it's about.", "type", eventType)

			return web.Abort(http.StatusBadRequest)
		}
		if err := handle(r, id); err != nil {
			return web.Fail(err)
		}
	}

	if err := event.Dispatch(r, WebhookReceived{Type: eventType, Payload: body}); err != nil {
		return web.Fail(err)
	}

	return web.Text("Webhook received")
}

// unlinkCustomer clears the chargebee_id of the models whose customer was
// deleted in Chargebee, and marks their subscriptions as cancelled, because
// Chargebee deletes those without an event of their own. The models themselves
// stay. Chargebee may send an event more than once, so it's fine if there are
// none left.
func unlinkCustomer[T any](ctx context.Context, id string) error {
	models, err := model.Query[T]().WhereEq("chargebee_id", id).Get(ctx)
	if err != nil {
		return err
	}
	// The subscriptions come first: if they fail, the next attempt still finds
	// the models by their chargebee_id.
	if err := markCancelled(ctx, model.Query[Subscription]().WhereIn("user_id", model.Keys(models))); err != nil {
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
