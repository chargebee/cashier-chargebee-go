package cashier_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/chargebee/cashier-chargebee-go"
)

func TestBillingPortalURL(t *testing.T) {
	client, fake := newApp(t)
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}

	got, err := cashier.BillingPortalURL(client.Context(), &user, "https://shop.example.com/dashboard")
	if err != nil {
		t.Fatal(err)
	}

	if got != "https://acme-test.chargebee.com/portal/access/abc" {
		t.Errorf("got %q", got)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != "POST" || fake.requests[0].URL.Path != "/api/v2/portal_sessions" {
		t.Fatalf("got %d requests, want 1 to create a portal session", len(fake.requests))
	}
	if form := fake.forms[0]; form.Get("customer[id]") != "cb_123" || form.Get("redirect_url") != "https://shop.example.com/dashboard" {
		t.Errorf("got form %v", form)
	}
}

func TestBillingPortalURLFailures(t *testing.T) {
	client, fake := newApp(t)

	if _, err := cashier.BillingPortalURL(client.Context(), &User{}, ""); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want ErrCustomerNotFound", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}

	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_deleted")}}
	fake.status = http.StatusNotFound
	if _, err := cashier.BillingPortalURL(client.Context(), &user, ""); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want ErrCustomerNotFound", err)
	}
	fake.status = http.StatusInternalServerError
	if _, err := cashier.BillingPortalURL(client.Context(), &user, ""); err == nil || errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want another error", err)
	}
}
