package cashier_test

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/chargebee-go/v4"
)

// withAddon saves sub_1 with the basic-monthly plan × 2 and the support-monthly
// addon × 3, and returns it.
func withAddon(t *testing.T) (*laraveltest.Client, *fakeChargebee, cashier.Subscription) {
	t.Helper()
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	fake.requests, fake.forms = nil, nil

	return client, fake, subscriptions(t, client, ada)[0]
}

func assertForm(t *testing.T, got url.Values, want url.Values) {
	t.Helper()
	if got.Encode() != want.Encode() {
		t.Errorf("sent %v, want %v", got, want)
	}
}

func lastRequest(t *testing.T, fake *fakeChargebee, path string) url.Values {
	t.Helper()
	if len(fake.requests) == 0 {
		t.Fatal("got no requests")
	}
	last := len(fake.requests) - 1
	if got := fake.requests[last].URL.Path; got != path {
		t.Fatalf("got a request to %s, want %s", got, path)
	}
	return fake.forms[last]
}

func TestAddingAnAddon(t *testing.T) {
	client, fake, s := withAddon(t)
	fake.itemType = "addon"
	fake.updated = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"basic-monthly","item_type":"plan","quantity":2},
		{"item_price_id":"support-monthly","item_type":"addon","quantity":3},
		{"item_price_id":"storage-monthly","item_type":"addon","quantity":4}]}`

	if err := s.AddPrice(client.Context(), "storage-monthly", 4, cashier.Prorate); err != nil {
		t.Fatal(err)
	}

	if got := fake.requests[0].URL.Path; got != "/api/v2/item_prices/storage-monthly" {
		t.Errorf("got a first request to %s, want the item price", got)
	}
	assertForm(t, lastRequest(t, fake, "/api/v2/subscriptions/sub_1/update_for_items"), url.Values{
		"subscription_items[item_price_id][0]": {"storage-monthly"},
		"subscription_items[quantity][0]":      {"4"},
		"prorate":                              {"true"},
	})
	assertItems(t, items(t, client, s),
		item{"support-monthly", chargebee.ItemTypeAddon, 3},
		item{"basic-monthly", chargebee.ItemTypePlan, 2},
		item{"storage-monthly", chargebee.ItemTypeAddon, 4})
}

func TestAddingAnAddonInATrialKeepsTheTrial(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	end := strconv.FormatInt(time.Now().Add(72*time.Hour).Unix(), 10)
	fake.subscription = strings.Replace(activeSubscription, `"active"`, `"in_trial","trial_end":`+end, 1)
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]
	fake.itemType = "addon"

	if err := s.AddPrice(client.Context(), "storage-monthly", 1); err != nil {
		t.Fatal(err)
	}

	if got := lastRequest(t, fake, "/api/v2/subscriptions/sub_1/update_for_items").Get("trial_end"); got != end {
		t.Errorf("sent trial_end %q, want %q", got, end)
	}
}

func TestAFlatFeeAddonTakesNoQuantity(t *testing.T) {
	client, fake, s := withAddon(t)
	fake.itemType, fake.pricing = "addon", "flat_fee"

	if err := s.AddPrice(client.Context(), "storage-monthly", 2); err == nil || !strings.Contains(err.Error(), "flat fee") {
		t.Errorf("got %v, want an error about the flat fee", err)
	}
	if got := fake.requests[len(fake.requests)-1].URL.Path; got != "/api/v2/item_prices/storage-monthly" {
		t.Errorf("got a request to %s after refusing", got)
	}

	if err := s.AddPrice(client.Context(), "storage-monthly", 1); err != nil {
		t.Fatal(err)
	}
	assertForm(t, lastRequest(t, fake, "/api/v2/subscriptions/sub_1/update_for_items"), url.Values{
		"subscription_items[item_price_id][0]": {"storage-monthly"},
	})
}

func TestAddPriceRefuses(t *testing.T) {
	client, fake, s := withAddon(t)
	ctx := client.Context()

	if err := s.AddPrice(ctx, "support-monthly", 1); !errors.Is(err, cashier.ErrDuplicatePrice) {
		t.Errorf("an addon that it has: got %v, want ErrDuplicatePrice", err)
	}
	if err := s.AddPrice(ctx, "storage-monthly", 0); err == nil {
		t.Error("a quantity of 0: got no error")
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests before checking the item price, want none", len(fake.requests))
	}

	for itemType, want := range map[string]string{"plan": "Swap", "charge": "is a charge"} {
		fake.itemType = itemType
		if err := s.AddPrice(ctx, "other", 1); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a %s: got %v, want an error mentioning %q", itemType, err, want)
		}
	}
	for _, r := range fake.requests {
		if strings.HasSuffix(r.URL.Path, "/update_for_items") {
			t.Errorf("changed the subscription after refusing")
		}
	}
}

func TestUpdatingAnAddonsQuantity(t *testing.T) {
	client, fake, s := withAddon(t)
	fake.updated = strings.Replace(activeSubscription, `"quantity":3`, `"quantity":7`, 1)

	if err := s.UpdateItemQuantity(client.Context(), "support-monthly", 7, cashier.NoProrate); err != nil {
		t.Fatal(err)
	}

	assertForm(t, lastRequest(t, fake, "/api/v2/subscriptions/sub_1/update_for_items"), url.Values{
		"subscription_items[item_price_id][0]": {"support-monthly"},
		"subscription_items[quantity][0]":      {"7"},
		"prorate":                              {"false"},
	})
	found, err := s.FindItem(client.Context(), "support-monthly")
	if err != nil || found.Quantity != 7 {
		t.Errorf("got %+v, %v, want the addon with quantity 7", found, err)
	}
}

func TestUpdatingThePlansQuantityThroughUpdateItemQuantity(t *testing.T) {
	client, fake, s := withAddon(t)

	if err := s.UpdateItemQuantity(client.Context(), "basic-monthly", 5); err != nil {
		t.Fatal(err)
	}

	assertForm(t, lastRequest(t, fake, "/api/v2/subscriptions/sub_1/update_for_items"), url.Values{
		"subscription_items[item_price_id][0]": {"basic-monthly"},
		"subscription_items[quantity][0]":      {"5"},
	})
}

func TestUpdateItemQuantityRefuses(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"basic-monthly","item_type":"plan","quantity":1},
		{"item_price_id":"setup-fee","item_type":"charge","quantity":1,"charge_on_event":"subscription_activation","charge_once":true}]}`
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]
	ctx := client.Context()
	fake.requests = nil

	if err := s.UpdateItemQuantity(ctx, "storage-monthly", 2); !errors.Is(err, cashier.ErrSubscriptionItemNotFound) {
		t.Errorf("an item that it doesn't have: got %v, want ErrSubscriptionItemNotFound", err)
	}
	if err := s.UpdateItemQuantity(ctx, "setup-fee", 2); err == nil || !strings.Contains(err.Error(), "charge") {
		t.Errorf("a charge: got %v, want an error", err)
	}
	if err := s.UpdateItemQuantity(ctx, "basic-monthly", 0); err == nil || !strings.Contains(err.Error(), "RemovePrice") {
		t.Errorf("a quantity of 0: got %v, want an error pointing to RemovePrice", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}
}

func TestRemovingAnAddonSendsTheOtherItemsBack(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"basic-monthly","item_type":"plan","quantity":1},
		{"item_price_id":"support-monthly","item_type":"addon","quantity":3},
		{"item_price_id":"storage-monthly","item_type":"addon","quantity":4},
		{"item_price_id":"bandwidth-monthly","item_type":"addon","quantity":1,"quantity_in_decimal":"2.5"},
		{"item_price_id":"setup-fee","item_type":"charge","quantity":1,"charge_on_event":"subscription_creation","charge_once":true}]}`
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]
	fake.requests, fake.forms = nil, nil
	fake.updated = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"basic-monthly","item_type":"plan","quantity":1},
		{"item_price_id":"storage-monthly","item_type":"addon","quantity":4},
		{"item_price_id":"bandwidth-monthly","item_type":"addon","quantity":1},
		{"item_price_id":"setup-fee","item_type":"charge","quantity":1}]}`

	if err := s.RemovePrice(client.Context(), "support-monthly", cashier.NoProrate); err != nil {
		t.Fatal(err)
	}

	if len(fake.requests) != 2 || fake.requests[0].URL.Path != "/api/v2/subscriptions/sub_1" {
		t.Fatalf("got %d requests, want it to retrieve the subscription, then change it", len(fake.requests))
	}
	assertForm(t, lastRequest(t, fake, "/api/v2/subscriptions/sub_1/update_for_items"), url.Values{
		"replace_items_list":                         {"true"},
		"prorate":                                    {"false"},
		"subscription_items[item_price_id][0]":       {"basic-monthly"},
		"subscription_items[item_price_id][1]":       {"storage-monthly"},
		"subscription_items[quantity][1]":            {"4"},
		"subscription_items[item_price_id][2]":       {"bandwidth-monthly"},
		"subscription_items[quantity_in_decimal][2]": {"2.5"},
		// Sent with its event, so Chargebee doesn't bill it again.
		"subscription_items[item_price_id][3]":    {"setup-fee"},
		"subscription_items[charge_on_option][3]": {"on_event"},
		"subscription_items[charge_on_event][3]":  {"subscription_creation"},
		"subscription_items[charge_once][3]":      {"true"},
	})
	if has, err := s.HasPrice(client.Context(), "support-monthly"); err != nil || has {
		t.Errorf("HasPrice after removing = %v, %v, want false", has, err)
	}
}

func TestRemovePriceRefuses(t *testing.T) {
	client, fake, s := withAddon(t)
	ctx := client.Context()

	if err := s.RemovePrice(ctx, "basic-monthly"); err == nil || !strings.Contains(err.Error(), "cancel") {
		t.Errorf("the plan: got %v, want an error", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("the plan: got %d requests, want none", len(fake.requests))
	}

	// Chargebee doesn't have it, even if the database does.
	if err := s.RemovePrice(ctx, "storage-monthly"); !errors.Is(err, cashier.ErrSubscriptionItemNotFound) {
		t.Errorf("an item that Chargebee doesn't have: got %v, want ErrSubscriptionItemNotFound", err)
	}

	for name, other := range map[string]string{
		"terms":    `{"item_price_id":"storage-monthly","item_type":"addon","quantity":1,"billing_cycles":3}`,
		"no event": `{"item_price_id":"setup-fee","item_type":"charge","quantity":1}`,
	} {
		fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
			{"item_price_id":"basic-monthly","item_type":"plan","quantity":2},
			{"item_price_id":"support-monthly","item_type":"addon","quantity":3},` + other + `]}`
		if err := s.RemovePrice(ctx, "support-monthly"); err == nil || !strings.Contains(err.Error(), "in Chargebee") {
			t.Errorf("another item with %s: got %v, want an error", name, err)
		}
	}
	for _, r := range fake.requests {
		if strings.HasSuffix(r.URL.Path, "/update_for_items") {
			t.Error("changed the subscription after refusing")
		}
	}
	if has, err := s.HasPrice(ctx, "support-monthly"); err != nil || !has {
		t.Errorf("HasPrice after refusing = %v, %v, want true", has, err)
	}
}

func TestSwappingKeepsAddons(t *testing.T) {
	client, fake, s := withAddon(t)
	fake.updated = strings.Replace(activeSubscription, `"basic-monthly"`, `"pro-monthly"`, 1)

	if err := s.Swap(client.Context(), "pro-monthly"); err != nil {
		t.Fatal(err)
	}

	if form := lastRequest(t, fake, "/api/v2/subscriptions/sub_1/update_for_items"); form.Has("replace_items_list") {
		t.Errorf("sent replace_items_list, which removes the addons: %v", form)
	}
	assertItems(t, items(t, client, s),
		item{"support-monthly", chargebee.ItemTypeAddon, 3},
		item{"pro-monthly", chargebee.ItemTypePlan, 2})
}
