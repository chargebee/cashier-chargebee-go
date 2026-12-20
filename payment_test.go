package cashier_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/chargebee/cashier-chargebee-go"
)

func TestPaymentURL(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")

	for returnURL, want := range map[string]string{
		"https://example.com/dashboard": "customer%5Bid%5D=cb_ada&redirect_url=https%3A%2F%2Fexample.com%2Fdashboard",
		"":                              "customer%5Bid%5D=cb_ada",
	} {
		link, err := cashier.PaymentURL(client.Context(), &ada, returnURL)
		if err != nil || link != "https://acme-test.chargebee.com/pages/v3/abc/collect_now" {
			t.Errorf("got %q, %v", link, err)
		}
		if got := fake.forms[len(fake.forms)-1].Encode(); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestPaymentURLErrors(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")

	if _, err := cashier.PaymentURL(client.Context(), &User{}, ""); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v for a user without a customer, want ErrCustomerNotFound", err)
	}
	fake.status = http.StatusNotFound
	if _, err := cashier.PaymentURL(client.Context(), &ada, ""); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v for a deleted customer, want ErrCustomerNotFound", err)
	}
	fake.status = http.StatusInternalServerError
	if _, err := cashier.PaymentURL(client.Context(), &ada, ""); err == nil || errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v when Chargebee failed, want another error", err)
	}
}
