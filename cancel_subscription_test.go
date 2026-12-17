package cashier_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/chargebee-go/v4"
)

func TestCancellingASubscriptionAtTheEndOfItsTerm(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]

	end := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	fake.subscription = `{"id":"sub_1","status":"non_renewing","cancelled_at":` + strconv.FormatInt(end.Unix(), 10) + `}`
	if err := cashier.CancelSubscription(client.Context(), &s); err != nil {
		t.Fatal(err)
	}

	last := len(fake.requests) - 1
	if path := fake.requests[last].URL.Path; path != "/api/v2/subscriptions/sub_1/cancel_for_items" {
		t.Errorf("got a request to %s", path)
	}
	if got := fake.forms[last].Encode(); got != "end_of_term=true" {
		t.Errorf("got %s, want only end_of_term=true", got)
	}
	for name, got := range map[string]cashier.Subscription{"given": s, "stored": subscriptions(t, client, ada)[0]} {
		if got.ChargebeeStatus != chargebee.SubscriptionStatusNonRenewing || got.EndsAt == nil || !got.EndsAt.Equal(end) || !got.Valid() {
			t.Errorf("the %s subscription is %+v, want it valid until %v", name, got, end)
		}
	}
}

func TestAFailedCancellationChangesNothing(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]

	fake.status = http.StatusInternalServerError
	if err := cashier.CancelSubscription(client.Context(), &s); err == nil || !strings.Contains(err.Error(), "cancelling") {
		t.Errorf("got %v, want an error about cancelling", err)
	}
	if got := subscriptions(t, client, ada)[0]; got.ChargebeeStatus != chargebee.SubscriptionStatusActive || got.EndsAt != nil {
		t.Errorf("the subscription changed: %+v", got)
	}
}

func TestRemovingAScheduledCancellation(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	end := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10)
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"non_renewing","cancelled_at":` + end + `}`
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]

	fake.status = http.StatusInternalServerError
	if err := cashier.RemoveScheduledCancellation(client.Context(), &s); err == nil {
		t.Error("got no error when Chargebee failed")
	}
	if got := subscriptions(t, client, ada)[0]; s.EndsAt == nil || got.EndsAt == nil {
		t.Errorf("a failure removed the end: %+v", got)
	}

	fake.status = http.StatusOK
	fake.subscription = activeSubscription
	if err := cashier.RemoveScheduledCancellation(client.Context(), &s); err != nil {
		t.Fatal(err)
	}
	if path := fake.requests[len(fake.requests)-1].URL.Path; path != "/api/v2/subscriptions/sub_1/remove_scheduled_cancellation" {
		t.Errorf("got a request to %s", path)
	}
	for name, got := range map[string]cashier.Subscription{"given": s, "stored": subscriptions(t, client, ada)[0]} {
		if got.ChargebeeStatus != chargebee.SubscriptionStatusActive || got.EndsAt != nil {
			t.Errorf("the %s subscription is %+v, want it active without an end", name, got)
		}
	}
}
