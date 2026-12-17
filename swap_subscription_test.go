package cashier_test

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/chargebee-go/v4"
)

func TestSwappingASubscriptionsPlan(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"non_renewing","cancelled_at":4102444800,
		"subscription_items":[{"item_price_id":"basic","item_type":"plan","quantity":2}]}`
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]

	fake.status = http.StatusInternalServerError
	if err := cashier.SwapSubscription(client.Context(), &s, "pro"); err == nil {
		t.Error("got no error when Chargebee failed")
	}
	if got := subscriptions(t, client, ada)[0]; s.ChargebeePrice != "basic" || got.ChargebeePrice != "basic" {
		t.Errorf("a failure changed the plan: %+v", got)
	}

	fake.status = http.StatusOK
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active",
		"subscription_items":[{"item_price_id":"pro","item_type":"plan","quantity":2}]}`
	if err := cashier.SwapSubscription(client.Context(), &s, "pro"); err != nil {
		t.Fatal(err)
	}
	last := len(fake.requests) - 1
	if path := fake.requests[last].URL.Path; path != "/api/v2/subscriptions/sub_1/update_for_items" {
		t.Errorf("got a request to %s", path)
	}
	want := url.Values{
		"subscription_items[item_price_id][0]": {"pro"},
		"subscription_items[quantity][0]":      {"2"},
		"replace_items_list":                   {"true"},
	}
	if got := fake.forms[last]; got.Encode() != want.Encode() {
		t.Errorf("got %v, want %v", got, want)
	}
	for name, got := range map[string]cashier.Subscription{"given": s, "stored": subscriptions(t, client, ada)[0]} {
		if got.ChargebeePrice != "pro" || got.Quantity != 2 || got.EndsAt != nil || got.UserID != ada.ID || got.ChargebeeStatus != chargebee.SubscriptionStatusActive {
			t.Errorf("the %s subscription is %+v, want it active on pro without an end", name, got)
		}
	}
}

func TestSwappingSendsAQuantityUnlessThePlanHasAFlatFee(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	stored := subscriptions(t, client, ada)[0]

	for _, test := range []struct {
		pricing  string
		quantity int32
		want     []string
	}{
		{"flat_fee", 1, nil},
		{"flat_fee", 3, nil},
		{"per_unit", 1, []string{"1"}},
		{"per_unit", 3, []string{"3"}},
		{"tiered", 0, []string{"1"}},
	} {
		s := stored
		s.Quantity = test.quantity
		fake.pricing = test.pricing
		if err := cashier.SwapSubscription(client.Context(), &s, "pro"); err != nil {
			t.Fatal(err)
		}
		last := len(fake.requests) - 1
		if path := fake.requests[last-1].URL.Path; path != "/api/v2/item_prices/pro" {
			t.Errorf("got a request to %s before the change, want the new plan's", path)
		}
		if got := fake.forms[last]["subscription_items[quantity][0]"]; !slices.Equal(got, test.want) {
			t.Errorf("%s from %d: got quantity %v, want %v", test.pricing, test.quantity, got, test.want)
		}
	}
}

func TestSwappingWithAProrationChoice(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]

	for want, options := range map[string][]cashier.UpdateOption{"": nil, "true": {cashier.Prorate}, "false": {cashier.NoProrate}} {
		if err := cashier.SwapSubscription(client.Context(), &s, "pro", options...); err != nil {
			t.Fatal(err)
		}
		if got := fake.forms[len(fake.forms)-1].Get("prorate"); got != want {
			t.Errorf("got prorate %q, want %q", got, want)
		}
	}
}

func TestSwappingKeepsOnlyATrialThatHasTimeLeft(t *testing.T) {
	for _, left := range []time.Duration{time.Hour, -time.Hour} {
		client, fake := newApp(t)
		ada := createUser(t, client, "cb_ada")
		end := strconv.FormatInt(time.Now().Add(left).Unix(), 10)
		fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"in_trial","trial_end":` + end + `,
			"subscription_items":[{"item_price_id":"basic","item_type":"plan","quantity":1}]}`
		sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
		s := subscriptions(t, client, ada)[0]

		if err := cashier.SwapSubscription(client.Context(), &s, "pro"); err != nil {
			t.Fatal(err)
		}
		form := fake.forms[len(fake.forms)-1]
		want := ""
		if left > 0 {
			want = end
		}
		if got := form.Get("trial_end"); got != want {
			t.Errorf("got trial_end %q with %v left, want %q", got, left, want)
		}
	}
}
