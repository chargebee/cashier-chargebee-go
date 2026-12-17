package cashier_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/chargebee/cashier-chargebee-go"
)

func TestUpcomingInvoice(t *testing.T) {
	client, fake := newApp(t)
	s := cashier.Subscription{ChargebeeID: "sub_1", ChargebeeStatus: "active"}

	fake.estimate = `{"subscription_estimate":{"next_billing_at":1900000000},"invoice_estimate":{"total":7000,"amount_due":5000,"currency_code":"USD"}}`
	got, err := cashier.UpcomingInvoice(client.Context(), &s)
	if err != nil || got == nil {
		t.Fatalf("got %v, %v", got, err)
	}
	if !got.Date.Equal(time.Unix(1900000000, 0)) || got.Total != 7000 || got.AmountDue != 5000 || got.CurrencyCode != "USD" {
		t.Errorf("got %+v of %+v", got, got.InvoiceEstimate)
	}
	if r := fake.requests[0]; r.Method != "GET" || r.URL.Path != "/api/v2/subscriptions/sub_1/renewal_estimate" {
		t.Errorf("got %s %s", r.Method, r.URL.Path)
	}

	// It's set to cancel before it would renew.
	fake.estimate = `{"subscription_estimate":{"status":"non_renewing"}}`
	if got, err := cashier.UpcomingInvoice(client.Context(), &s); got != nil || err != nil {
		t.Errorf("got %v, %v, want neither an invoice nor an error", got, err)
	}

	fake.status = http.StatusInternalServerError
	if _, err := cashier.UpcomingInvoice(client.Context(), &s); err == nil {
		t.Error("got no error when Chargebee failed")
	}

	requests := len(fake.requests)
	for _, s := range []cashier.Subscription{
		{ChargebeeID: "sub_1", ChargebeeStatus: "cancelled"},
		{ChargebeeID: "sub_1", ChargebeeStatus: "paused"},
	} {
		if got, err := cashier.UpcomingInvoice(client.Context(), &s); got != nil || err != nil {
			t.Errorf("got %v, %v for one that's %s", got, err, s.ChargebeeStatus)
		}
	}
	if len(fake.requests) != requests {
		t.Error("asked Chargebee about a subscription that isn't billed")
	}
}
