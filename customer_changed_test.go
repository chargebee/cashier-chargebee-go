package cashier_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schema"

	"github.com/chargebee/cashier-chargebee-go"
)

var _ cashier.CustomerReceiver = (*User)(nil)

func (u *User) FromChargebeeCustomer(customer *chargebee.Customer) db.Values {
	return db.Values{"name": customer.FirstName, "email": customer.Email}
}

// The event's own copy of the customer is out of date.
const customerChanged = `{"id":"ev_2","api_version":"v2","event_type":"customer_changed","content":{"customer":{"id":"cb_ada","first_name":"Old"}}}`

func TestChangingACustomerUpdatesOnlyTheirUser(t *testing.T) {
	client, fake := newApp(t)
	ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")
	fake.customer = `{"id":"cb_ada","first_name":"Ada King","email":"king@example.com"}`

	sendWebhook(client, "chargebee", "secret", customerChanged).AssertOK()

	if len(fake.requests) != 1 || fake.requests[0].Method != "GET" || fake.requests[0].URL.Path != "/api/v2/customers/cb_ada" {
		t.Errorf("got %d requests, want 1 to retrieve the customer, and none to update it", len(fake.requests))
	}
	if got := stored(t, client.Context(), ada.ID); got.Name != "Ada King" || got.Email != "king@example.com" || !got.HasChargebeeID() {
		t.Errorf("got %+v, want the customer's details", got)
	}
	if got := stored(t, client.Context(), grace.ID); got.Name != grace.Name || got.Email != grace.Email {
		t.Errorf("another customer's user was changed: %+v", got)
	}
}

func TestChangingACustomerWithoutAUserIsIgnored(t *testing.T) {
	client, fake := newApp(t)

	sendWebhook(client, "chargebee", "secret", customerChanged).AssertOK()

	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}
}

func TestChangingACustomerWhenChargebeeFails(t *testing.T) {
	client, fake := newApp(t, laraveltest.Env(map[string]string{"APP_DEBUG": "false"}))
	user := createUser(t, client, "cb_ada")

	// Chargebee sends the event again after a 500.
	fake.status = http.StatusInternalServerError
	sendWebhook(client, "chargebee", "secret", customerChanged).AssertStatus(http.StatusInternalServerError)
	// The customer was deleted since.
	fake.status = http.StatusNotFound
	sendWebhook(client, "chargebee", "secret", customerChanged).AssertOK()

	if got := stored(t, client.Context(), user.ID); got.Name != user.Name {
		t.Errorf("got name %q, want it unchanged", got.Name)
	}
}

func TestChangingACustomerToATakenEmailIsNotRetried(t *testing.T) {
	client, fake := newApp(t)
	err := schema.Alter(client.Context(), "users", func(table *schema.Blueprint) { table.Unique("email") })
	if err != nil {
		t.Fatal(err)
	}
	ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")
	fake.customer = strings.ReplaceAll(`{"id":"cb_ada","first_name":"Ada","email":"EMAIL"}`, "EMAIL", grace.Email)

	sendWebhook(client, "chargebee", "secret", customerChanged).AssertOK()

	if got := stored(t, client.Context(), ada.ID); got.Email != ada.Email {
		t.Errorf("got email %q, want it unchanged", got.Email)
	}
}
