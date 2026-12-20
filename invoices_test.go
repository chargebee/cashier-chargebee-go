package cashier_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/chargebee/cashier-chargebee-go"
)

func TestInvoices(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")

	got, err := cashier.Invoices(client.Context(), &ada)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Id != "inv_2" || got[1].Id != "inv_1" || got[0].Total != 70000 {
		t.Errorf("got %+v, want Chargebee's two invoices in its order", got)
	}
	query := fake.requests[len(fake.requests)-1].URL.Query()
	for name, want := range map[string]string{
		"customer_id[is]": "cb_ada", "status[is_not]": "pending", "sort_by[desc]": "date", "limit": "24",
	} {
		if query.Get(name) != want {
			t.Errorf("got %s=%q, want %q", name, query.Get(name), want)
		}
	}

	fake.status = http.StatusInternalServerError
	if _, err := cashier.Invoices(client.Context(), &ada); err == nil {
		t.Error("got no error when Chargebee failed")
	}
	before := len(fake.requests)
	if got, err := cashier.Invoices(client.Context(), &User{}); err != nil || len(got) != 0 || len(fake.requests) != before {
		t.Errorf("got %v, %v for a user without a customer, want none without asking Chargebee", got, err)
	}
}

func TestInvoicePDFURL(t *testing.T) {
	client, fake := newApp(t)
	ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")

	link, err := cashier.InvoicePDFURL(client.Context(), &ada, "inv_1")
	if err != nil || link != "https://acme-test.chargebee.com/invoice.pdf" {
		t.Errorf("got %q, %v", link, err)
	}

	before := len(fake.requests)
	if link, err := cashier.InvoicePDFURL(client.Context(), &grace, "inv_1"); link != "" || !errors.Is(err, cashier.ErrInvoiceNotFound) {
		t.Errorf("got %q, %v for another user's invoice, want ErrInvoiceNotFound", link, err)
	}
	for _, r := range fake.requests[before:] {
		if r.Method == http.MethodPost {
			t.Errorf("asked for another user's PDF: %s", r.URL.Path)
		}
	}
	if _, err := cashier.InvoicePDFURL(client.Context(), &User{}, "inv_1"); !errors.Is(err, cashier.ErrInvoiceNotFound) {
		t.Errorf("got %v for a user without a customer, want ErrInvoiceNotFound", err)
	}

	fake.status = http.StatusNotFound
	if _, err := cashier.InvoicePDFURL(client.Context(), &ada, "nope"); !errors.Is(err, cashier.ErrInvoiceNotFound) {
		t.Errorf("got %v for a missing invoice, want ErrInvoiceNotFound", err)
	}
	fake.status = http.StatusInternalServerError
	if _, err := cashier.InvoicePDFURL(client.Context(), &ada, "inv_1"); err == nil || errors.Is(err, cashier.ErrInvoiceNotFound) {
		t.Errorf("got %v when Chargebee failed, want another error", err)
	}
}
