package cashier_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"github.com/chargebee/cashier-chargebee-go"
)

const customerDeleted = `{"id":"ev_1","api_version":"v2","event_type":"customer_deleted","content":{"customer":{"id":"cb_ada","deleted":true}}}`

func sendWebhook(client *laraveltest.Client, username, password, body string) *webtest.Response {
	r := httptest.NewRequest("POST", "/chargebee/webhook", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if username != "" {
		r.SetBasicAuth(username, password)
	}
	return client.Do(r)
}

func createUser(t testing.TB, client *laraveltest.Client, chargebeeID string) User {
	t.Helper()
	user := User{Name: chargebeeID, Email: chargebeeID + "@example.com", Billable: cashier.Billable{ChargebeeID: &chargebeeID}}
	if err := model.Create(client.Context(), &user); err != nil {
		t.Fatal(err)
	}
	return user
}

// linked reports whether the user, who must still exist, has a Chargebee ID.
func linked(t testing.TB, client *laraveltest.Client, user User) bool {
	t.Helper()
	found := stored(t, client.Context(), user.ID)
	return found.HasChargebeeID()
}

func TestDeletingACustomerUnlinksOnlyTheirUser(t *testing.T) {
	client, fake := newApp(t)
	events := eventtest.New(client, eventtest.Only(cashier.WebhookReceived{}))
	ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")

	sendWebhook(client, "chargebee", "secret", customerDeleted).AssertOK()

	if linked(t, client, ada) {
		t.Error("the deleted customer's user still has a chargebee_id")
	}
	if !linked(t, client, grace) {
		t.Error("another customer's user was unlinked")
	}
	events.AssertDispatched(func(e cashier.WebhookReceived) bool {
		return e.Type == chargebee.EventTypeCustomerDeleted && string(e.Payload) == customerDeleted
	})

	// Chargebee may send the same event again.
	sendWebhook(client, "chargebee", "secret", customerDeleted).AssertOK()

	if len(fake.requests) != 0 {
		t.Errorf("got %d requests to Chargebee, want none", len(fake.requests))
	}
}

func TestWebhooksNeedTheRightCredentials(t *testing.T) {
	client, _ := newApp(t)
	user := createUser(t, client, "cb_ada")

	sendWebhook(client, "", "", customerDeleted).AssertStatus(http.StatusUnauthorized)
	sendWebhook(client, "chargebee", "wrong", customerDeleted).AssertStatus(http.StatusUnauthorized)
	sendWebhook(client, "wrong", "secret", customerDeleted).AssertStatus(http.StatusUnauthorized)

	if !linked(t, client, user) {
		t.Error("an unauthenticated webhook unlinked the user")
	}
}

func TestWebhooksAreRejectedWithoutConfiguredCredentials(t *testing.T) {
	client, _ := newApp(t, laraveltest.Env(map[string]string{
		"CASHIER_WEBHOOK_USERNAME": "",
		"CASHIER_WEBHOOK_PASSWORD": "",
	}))
	user := createUser(t, client, "cb_ada")

	r := httptest.NewRequest("POST", "/chargebee/webhook", strings.NewReader(customerDeleted))
	r.Header.Set("Content-Type", "application/json")
	r.SetBasicAuth("", "")
	client.Do(r).AssertStatus(http.StatusUnauthorized)

	if !linked(t, client, user) {
		t.Error("the webhook unlinked the user")
	}
}

func TestOtherAndInvalidEventsChangeNothing(t *testing.T) {
	client, _ := newApp(t)
	user := createUser(t, client, "cb_ada")

	for body, status := range map[string]int{
		strings.Replace(customerDeleted, "customer_deleted", "customer_created", 1): http.StatusOK,
		strings.Replace(customerDeleted, `"v2"`, `"v1"`, 1):                         http.StatusBadRequest,
		`{"event_type":"customer_changed","content":{}}`:                            http.StatusBadRequest,
		`{"event_type":"customer_deleted","content":{}}`:                            http.StatusBadRequest,
		`{"event_type":"customer_deleted","content":{"customer":{}}}`:               http.StatusBadRequest,
	} {
		sendWebhook(client, "chargebee", "secret", body).AssertStatus(status)
	}

	if !linked(t, client, user) {
		t.Error("the user was unlinked")
	}
}
