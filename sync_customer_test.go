package cashier_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/chargebee/cashier-chargebee-go"
)

func TestSyncCustomerSendsTheUsersDetails(t *testing.T) {
	client, fake := newApp(t)

	user := User{Name: "Grace", Email: "grace@example.com", Billable: cashier.Billable{ChargebeeID: new("cb_123")}}
	customer, err := cashier.SyncCustomer(client.Context(), &user)
	if err != nil {
		t.Fatal(err)
	}

	if customer.Id != "cb_123" {
		t.Errorf("got customer %q, want cb_123", customer.Id)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(fake.requests))
	}
	if r := fake.requests[0]; r.Method != "POST" || r.URL.Path != "/api/v2/customers/cb_123" {
		t.Errorf("got %s %s", r.Method, r.URL.Path)
	}
	form := fake.forms[0]
	if form.Get("first_name") != "Grace" || form.Get("email") != "grace@example.com" {
		t.Errorf("got form %v", form)
	}
	if !form.Has("last_name") || form.Get("last_name") != "" {
		t.Errorf("got form %v, want an empty last_name that clears the old one", form)
	}
	if form.Has("phone") {
		t.Errorf("got form %v, want no phone, which would clear it", form)
	}
}

func TestSyncCustomerWithoutACustomer(t *testing.T) {
	client, fake := newApp(t)

	if _, err := cashier.SyncCustomer(client.Context(), &User{Name: "Ada"}); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want ErrCustomerNotFound", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}
}

func TestSyncCustomerFailures(t *testing.T) {
	client, fake := newApp(t)
	user := User{Name: "Ada", Billable: cashier.Billable{ChargebeeID: new("cb_deleted")}}

	fake.status = http.StatusNotFound
	if _, err := cashier.SyncCustomer(client.Context(), &user); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want ErrCustomerNotFound", err)
	}

	fake.status = http.StatusInternalServerError
	if _, err := cashier.SyncCustomer(client.Context(), &user); err == nil || errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want another error", err)
	}
}
