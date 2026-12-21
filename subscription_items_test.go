package cashier_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/chargebee-go/v4"
)

type item struct {
	price    string
	itemType chargebee.ItemType
	quantity int32
}

func items(t testing.TB, client *laraveltest.Client, s cashier.Subscription) []item {
	t.Helper()
	found, err := s.Items(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := []item{}
	for _, i := range found {
		if i.SubscriptionID != s.ID {
			t.Errorf("got an item of subscription %d, want %d", i.SubscriptionID, s.ID)
		}
		got = append(got, item{i.ChargebeePrice, i.ItemType, i.Quantity})
	}
	return got
}

func assertItems(t testing.TB, got []item, want ...item) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got items %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got items %v, want %v", got, want)
			return
		}
	}
}

func TestAWebhookSavesEveryItem(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"basic-monthly","item_type":"plan","quantity":2},
		{"item_price_id":"support-monthly","item_type":"addon","quantity":3},
		{"item_price_id":"setup-fee","item_type":"charge","quantity":1}]}`

	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	s := subscriptions(t, client, ada)[0]
	if s.ChargebeePrice != "basic-monthly" || s.Quantity != 2 {
		t.Errorf("got the plan %q with quantity %d, want basic-monthly with 2", s.ChargebeePrice, s.Quantity)
	}
	assertItems(t, items(t, client, s),
		item{"basic-monthly", chargebee.ItemTypePlan, 2},
		item{"support-monthly", chargebee.ItemTypeAddon, 3},
		item{"setup-fee", chargebee.ItemTypeCharge, 1})
}

func TestALaterEventReplacesTheItems(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	// The addon's quantity changed, and a new addon replaced the plan's other one.
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"basic-monthly","item_type":"plan","quantity":2},
		{"item_price_id":"storage-monthly","item_type":"addon","quantity":1}]}`
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	s := subscriptions(t, client, ada)[0]
	assertItems(t, items(t, client, s),
		item{"basic-monthly", chargebee.ItemTypePlan, 2},
		item{"storage-monthly", chargebee.ItemTypeAddon, 1})

	// Chargebee removed the addon.
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"basic-monthly","item_type":"plan","quantity":5}]}`
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	assertItems(t, items(t, client, s), item{"basic-monthly", chargebee.ItemTypePlan, 5})
}

func TestADeletedSubscriptionKeepsItsItems(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	sendWebhook(client, "chargebee", "secret",
		`{"id":"ev_9","api_version":"v2","event_type":"subscription_deleted","content":{"subscription":{"id":"sub_1"}}}`).AssertOK()

	s := subscriptions(t, client, ada)[0]
	if s.ChargebeeStatus != chargebee.SubscriptionStatusCancelled {
		t.Errorf("got status %q, want cancelled", s.ChargebeeStatus)
	}
	if got := items(t, client, s); len(got) != 2 {
		t.Errorf("got items %v, want the 2 that it had", got)
	}
}

func TestChangingASubscriptionSavesItsItems(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]

	// Swapping removes the addon.
	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
		{"item_price_id":"pro-monthly","item_type":"plan","quantity":2}]}`
	if err := s.Swap(client.Context(), "pro-monthly"); err != nil {
		t.Fatal(err)
	}

	assertItems(t, items(t, client, s), item{"pro-monthly", chargebee.ItemTypePlan, 2})
}

func TestFindingAnItem(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	s := subscriptions(t, client, ada)[0]
	ctx := client.Context()

	found, err := s.FindItem(ctx, "support-monthly")
	if err != nil {
		t.Fatal(err)
	}
	if found.ItemType != chargebee.ItemTypeAddon || found.Quantity != 3 {
		t.Errorf("got %+v, want the addon with quantity 3", found)
	}

	_, err = s.FindItem(ctx, "storage-monthly")
	if !errors.Is(err, cashier.ErrSubscriptionItemNotFound) {
		t.Errorf("got %v, want ErrSubscriptionItemNotFound", err)
	}
	if _, ok := errors.AsType[*db.NotFoundError](err); !ok {
		t.Errorf("got %v, want it to wrap the framework's not-found error", err)
	}

	for prices, want := range map[string]bool{"support-monthly": true, "basic-monthly": true, "storage-monthly": false} {
		if got, err := s.HasPrice(ctx, prices); err != nil || got != want {
			t.Errorf("HasPrice(%q) = %v, %v, want %v", prices, got, err, want)
		}
	}
	if got, err := s.HasPrice(ctx, "storage-monthly", "support-monthly"); err != nil || !got {
		t.Errorf("HasPrice with one of two = %v, %v, want true", got, err)
	}
	if got, err := s.HasPrice(ctx); err != nil || got {
		t.Errorf("HasPrice with none = %v, %v, want false", got, err)
	}
}

func TestTheMigrationGivesExistingSubscriptionsTheirPlan(t *testing.T) {
	// It runs after the package creates subscriptions, and before it creates
	// subscription_items, like a subscription saved by an older version.
	older := db.Migration{
		Name: "2026_12_18_000001_save_a_subscription",
		Run: func(ctx context.Context) error {
			now := time.Now().UTC()
			if err := db.Table("users").Insert(ctx, db.Values{
				"name": "Ada", "email": "ada@example.com", "chargebee_id": "cb_ada", "created_at": now, "updated_at": now,
			}); err != nil {
				return err
			}
			return db.Table("subscriptions").Insert(ctx,
				db.Values{"user_id": 1, "chargebee_id": "sub_1", "chargebee_status": "active", "chargebee_price": "basic-monthly",
					"quantity": 4, "created_at": now, "updated_at": now},
				// One without a plan gets no item.
				db.Values{"user_id": 1, "chargebee_id": "sub_2", "chargebee_status": "cancelled", "chargebee_price": "",
					"quantity": 0, "created_at": now, "updated_at": now})
		},
	}
	client, _ := newAppWithMigrations(t, []db.Migration{older})

	found := subscriptions(t, client, stored(t, client.Context(), 1))
	if len(found) != 2 {
		t.Fatalf("got %d subscriptions, want 2", len(found))
	}
	assertItems(t, items(t, client, found[1]), item{"basic-monthly", chargebee.ItemTypePlan, 4})
	assertItems(t, items(t, client, found[0]))
}
