package cashier_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/chargebee-go/v4"
)

func TestInvoicePrice(t *testing.T) {
	client, fake := newApp(t)
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}

	invoice, err := cashier.InvoicePrice(client.Context(), &user, "setup-fee-usd", 2)
	if err != nil {
		t.Fatal(err)
	}

	if invoice.Id != "inv_3" || invoice.Status != chargebee.InvoiceStatusPaid {
		t.Errorf("got invoice %s %s, want inv_3 paid", invoice.Id, invoice.Status)
	}
	if got := fake.requests[0].URL.Path; got != "/api/v2/invoices/create_for_charge_items_and_charges" {
		t.Errorf("got %s", got)
	}
	assertForm(t, fake.forms[0], url.Values{
		"customer_id":                   {"cb_123"},
		"item_prices[item_price_id][0]": {"setup-fee-usd"},
		"item_prices[quantity][0]":      {"2"},
	})
	if got := fake.requests[0].Header.Get("chargebee-idempotency-key"); got != "" {
		t.Errorf("got idempotency key %q, want none", got)
	}
}

func TestTabInvoice(t *testing.T) {
	client, fake := newApp(t)
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}
	tab := cashier.Tab{
		ItemPriceIDs:   []string{"tshirt-usd", "mug-usd"},
		Quantities:     map[string]int32{"tshirt-usd": 5},
		Charges:        []cashier.Charge{{Amount: 500, Description: "Gift wrapping"}},
		CurrencyCode:   "USD",
		CouponIDs:      []string{"SUMMER"},
		IdempotencyKey: "order-42",
	}

	if _, err := tab.Invoice(client.Context(), &user); err != nil {
		t.Fatal(err)
	}

	assertForm(t, fake.forms[0], url.Values{
		"customer_id":                   {"cb_123"},
		"currency_code":                 {"USD"},
		"item_prices[item_price_id][0]": {"tshirt-usd"},
		"item_prices[quantity][0]":      {"5"},
		"item_prices[item_price_id][1]": {"mug-usd"},
		"item_prices[quantity][1]":      {"1"},
		"charges[amount][0]":            {"500"},
		"charges[description][0]":       {"Gift wrapping"},
		"coupon_ids[0]":                 {"SUMMER"},
	})
	if got := fake.requests[0].Header.Get("chargebee-idempotency-key"); got != "order-42" {
		t.Errorf("got idempotency key %q, want order-42", got)
	}
}

func TestTabRefusesBeforeCallingChargebee(t *testing.T) {
	client, fake := newApp(t)
	ctx := client.Context()
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}

	for name, tab := range map[string]cashier.Tab{
		"nothing":                      {},
		"a quantity for another price": {ItemPriceIDs: []string{"fee-usd"}, Quantities: map[string]int32{"mug-usd": 2}},
		"a zero quantity":              {ItemPriceIDs: []string{"fee-usd"}, Quantities: map[string]int32{"fee-usd": 0}},
		"a charge without currency":    {Charges: []cashier.Charge{{Amount: 500, Description: "Fee"}}},
		"a charge without amount":      {CurrencyCode: "USD", Charges: []cashier.Charge{{Description: "Fee"}}},
		"a negative charge":            {CurrencyCode: "USD", Charges: []cashier.Charge{{Amount: -5, Description: "Fee"}}},
		"a charge without text":        {CurrencyCode: "USD", Charges: []cashier.Charge{{Amount: 500}}},
	} {
		if _, err := tab.Invoice(ctx, &user); err == nil {
			t.Errorf("%s: got no error", name)
		}
	}
	if _, err := cashier.InvoicePrice(ctx, &User{}, "fee-usd", 1); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("without a customer: got %v, want ErrCustomerNotFound", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}
}

func TestTabRefusals(t *testing.T) {
	client, fake := newApp(t)
	ctx := client.Context()
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}

	for _, test := range []struct {
		name, refusal string
		want          error
	}{
		{"no payment method", `{"message":"Charge operation failed as there is no valid card on file","type":"payment",
			"api_error_code":"payment_method_not_present","http_status_code":402}`, cashier.ErrNoPaymentMethod},
		{"an unknown coupon", `{"message":"coupon_ids[0] : The NOPE referenced in parameter coupon_ids[0] is not present","type":"invalid_request",
			"api_error_code":"resource_not_found","param":"coupon_ids[0]","http_status_code":404}`, cashier.ErrInvalidCoupon},
	} {
		fake.refusal = test.refusal
		_, err := cashier.InvoicePrice(ctx, &user, "fee-usd", 1)
		if !errors.Is(err, test.want) {
			t.Errorf("%s: got %v, want %v", test.name, err, test.want)
		}
		if _, ok := errors.AsType[*chargebee.Error](err); !ok {
			t.Errorf("%s: got %v, want it to wrap Chargebee's error", test.name, err)
		}
	}

	// Chargebee's other refusals come back as they are.
	fake.refusal = `{"message":"charge item price must be present to create invoice.","type":"invalid_request",
		"api_error_code":"param_wrong_value","http_status_code":400}`
	_, err := cashier.InvoicePrice(ctx, &user, "basic-usd-monthly", 1)
	if err == nil || errors.Is(err, cashier.ErrNoPaymentMethod) || errors.Is(err, cashier.ErrInvalidCoupon) ||
		!strings.Contains(err.Error(), "charge item price") {
		t.Errorf("a plan: got %v, want Chargebee's refusal", err)
	}
}
