package cashier_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/chargebee/chargebee-go/v4"

	"github.com/chargebee/cashier-chargebee-go"
)

func TestCheckoutURL(t *testing.T) {
	client, fake := newApp(t)
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}

	got, err := cashier.CheckoutURL(client.Context(), &user, "https://shop.example.com/dashboard", "basic-monthly", "support-monthly")
	if err != nil {
		t.Fatal(err)
	}

	if got != "https://acme-test.chargebee.com/pages/v4/abc" {
		t.Errorf("got %q", got)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != "POST" || fake.requests[0].URL.Path != "/api/v2/hosted_pages/checkout_new_for_items" {
		t.Fatalf("got %d requests, want 1 to create a checkout", len(fake.requests))
	}
	for param, want := range map[string]string{
		"customer[id]":                         "cb_123",
		"redirect_url":                         "https://shop.example.com/dashboard",
		"cancel_url":                           "https://shop.example.com/dashboard",
		"subscription_items[item_price_id][0]": "basic-monthly",
		"subscription_items[quantity][0]":      "1",
		"subscription_items[item_price_id][1]": "support-monthly",
		"subscription_items[quantity][1]":      "1",
	} {
		if got := fake.forms[0].Get(param); got != want {
			t.Errorf("got %s %q, want %q", param, got, want)
		}
	}
}

func TestCheckoutWithATrial(t *testing.T) {
	client, fake := newApp(t)
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}
	checkout := cashier.Checkout{ItemPriceIDs: []string{"basic"}, ReturnURL: "https://shop.example.com", TrialEnd: time.Unix(4102444800, 0)}

	if got, err := checkout.URL(client.Context(), &user); err != nil || got != "https://acme-test.chargebee.com/pages/v4/abc" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got := fake.forms[0].Get("subscription[trial_end]"); got != "4102444800" {
		t.Errorf("got a trial until %q", got)
	}
	if got := fake.forms[0].Get("redirect_url"); got != "https://shop.example.com" {
		t.Errorf("got a return to %q", got)
	}

	if _, err := cashier.CheckoutURL(client.Context(), &user, "", "basic"); err != nil {
		t.Fatal(err)
	}
	if fake.forms[1].Has("subscription[trial_end]") {
		t.Error("CheckoutURL overrode the plan's own trial")
	}
}

func TestCheckoutWithACoupon(t *testing.T) {
	client, fake := newApp(t)
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}
	checkout := cashier.Checkout{ItemPriceIDs: []string{"basic"}, CouponIDs: []string{"WELCOME", "SUMMER"}}

	if _, err := checkout.URL(client.Context(), &user); err != nil {
		t.Fatal(err)
	}
	if form := fake.forms[0]; form.Get("coupon_ids[0]") != "WELCOME" || form.Get("coupon_ids[1]") != "SUMMER" {
		t.Errorf("got form %v, want both coupons", form)
	}

	for param, want := range map[string]bool{
		"coupon_ids[0]":                        true, // Unknown, expired, or used up.
		"subscription[coupon]":                 true, // Not for this plan.
		"subscription_items[item_price_id][0]": false,
		"":                                     false,
	} {
		fake.refusal = `{"message":"refused","type":"invalid_request","api_error_code":"invalid_request","param":"` + param + `","http_status_code":400}`
		_, err := checkout.URL(client.Context(), &user)
		if err == nil || errors.Is(err, cashier.ErrInvalidCoupon) != want {
			t.Errorf("got %v when Chargebee refuses %q, want ErrInvalidCoupon: %t", err, param, want)
		}
		if _, ok := errors.AsType[*chargebee.Error](err); !ok {
			t.Errorf("got %v, want it to keep Chargebee's error", err)
		}
	}
}

func TestCheckoutURLFailures(t *testing.T) {
	client, fake := newApp(t)
	ctx := client.Context()
	user := User{Billable: cashier.Billable{ChargebeeID: new("cb_123")}}

	if _, err := cashier.CheckoutURL(ctx, &User{}, "", "basic"); !errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want ErrCustomerNotFound", err)
	}
	if _, err := cashier.CheckoutURL(ctx, &user, ""); err == nil {
		t.Error("got no error for a checkout without a plan")
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}

	// Here, it's the item price that Chargebee doesn't find.
	fake.status = http.StatusNotFound
	if _, err := cashier.CheckoutURL(ctx, &user, "", "wrong"); err == nil || errors.Is(err, cashier.ErrCustomerNotFound) {
		t.Errorf("got %v, want another error", err)
	}
}
