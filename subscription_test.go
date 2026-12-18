package cashier_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/chargebee-go/v4"
)

const subscriptionCreated = `{"id":"ev_3","api_version":"v2","event_type":"subscription_created","content":{"subscription":{"id":"sub_1"}}}`

const activeSubscription = `{"id":"sub_1","customer_id":"cb_ada","status":"active","subscription_items":[
	{"item_price_id":"support-monthly","item_type":"addon","quantity":3},
	{"item_price_id":"basic-monthly","item_type":"plan","quantity":2}]}`

func subscriptions(t testing.TB, client *laraveltest.Client, user User) []cashier.Subscription {
	t.Helper()
	found, err := cashier.Subscriptions(client.Context(), &user)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestANewSubscriptionIsSavedForItsUser(t *testing.T) {
	client, fake := newApp(t)
	ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")
	fake.subscription = activeSubscription

	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	if len(fake.requests) != 1 || fake.requests[0].URL.Path != "/api/v2/subscriptions/sub_1" {
		t.Errorf("got %d requests, want 1 to retrieve the subscription", len(fake.requests))
	}
	found := subscriptions(t, client, ada)
	if len(found) != 1 {
		t.Fatalf("got %d subscriptions, want 1", len(found))
	}
	s := found[0]
	if s.UserID != ada.ID || s.ChargebeeID != "sub_1" || s.ChargebeeStatus != chargebee.SubscriptionStatusActive ||
		s.ChargebeePrice != "basic-monthly" || s.Quantity != 2 || s.TrialEndsAt != nil || s.EndsAt != nil {
		t.Errorf("got %+v", s)
	}
	if got := subscriptions(t, client, grace); len(got) != 0 {
		t.Errorf("another user got %d subscriptions", len(got))
	}
}

func TestARepeatedEventUpdatesTheSubscription(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	fake.subscription = `{"id":"sub_1","customer_id":"cb_ada","status":"non_renewing","trial_end":1800000000,"cancelled_at":1900000000,
		"subscription_items":[{"item_price_id":"pro-monthly","item_type":"plan","quantity":1}]}`
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()

	found := subscriptions(t, client, ada)
	if len(found) != 1 {
		t.Fatalf("got %d subscriptions, want 1", len(found))
	}
	s := found[0]
	if s.ChargebeeStatus != chargebee.SubscriptionStatusNonRenewing || s.ChargebeePrice != "pro-monthly" || s.Quantity != 1 {
		t.Errorf("got %+v", s)
	}
	if s.TrialEndsAt == nil || !s.TrialEndsAt.Equal(time.Unix(1800000000, 0)) || s.EndsAt == nil || !s.EndsAt.Equal(time.Unix(1900000000, 0)) {
		t.Errorf("got a trial end of %v and an end of %v", s.TrialEndsAt, s.EndsAt)
	}
}

func TestSubscriptionsThatAreNotSaved(t *testing.T) {
	client, fake := newApp(t, laraveltest.Env(map[string]string{"APP_DEBUG": "false"}))
	grace := createUser(t, client, "cb_grace")

	// Its customer isn't in this application.
	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	// It was deleted since.
	fake.status = http.StatusNotFound
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	// Chargebee sends the event again after a 500.
	fake.status = http.StatusInternalServerError
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertStatus(http.StatusInternalServerError)

	sendWebhook(client, "chargebee", "secret", `{"event_type":"subscription_created","content":{"customer":{"id":"cb_grace"}}}`).
		AssertStatus(http.StatusBadRequest)

	if got := subscriptions(t, client, grace); len(got) != 0 {
		t.Errorf("got %d subscriptions, want none", len(got))
	}
}

type Team struct {
	ID string
	cashier.Billable
}

func (*Team) ChargebeeCustomer() *chargebee.CustomerCreateRequest {
	return &chargebee.CustomerCreateRequest{}
}

func TestAModelNeedsAnIntegerID(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(map[string]string{"CHARGEBEE_SITE": "acme-test", "CHARGEBEE_API_KEY": "test_key"}),
		Packages: []laravel.Package{cashier.New[Team]()},
	})
	if err == nil || !strings.Contains(err.Error(), "needs an int64") {
		t.Errorf("got %v, want an error about the ID", err)
	}
}

func TestSubscriptionEventsUpdateTheSubscription(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")

	for _, change := range []struct{ event, status string }{
		// The first event saves a subscription that the application missed.
		{"subscription_changed", "active"},
		{"subscription_cancellation_scheduled", "non_renewing"},
		{"subscription_scheduled_cancellation_removed", "active"},
		{"subscription_paused", "paused"},
		{"subscription_resumed", "active"},
		{"subscription_cancelled", "cancelled"},
		{"subscription_reactivated", "active"},
		{"subscription_renewed", "active"},
	} {
		fake.subscription = strings.Replace(activeSubscription, `"active"`, `"`+change.status+`"`, 1)
		body := strings.Replace(subscriptionCreated, "subscription_created", change.event, 1)
		sendWebhook(client, "chargebee", "secret", body).AssertOK()

		if got := subscriptions(t, client, ada); len(got) != 1 || string(got[0].ChargebeeStatus) != change.status {
			t.Errorf("after %s, got %+v, want one %s subscription", change.event, got, change.status)
		}
	}
}

func TestDeletedSubscriptionsAreCancelled(t *testing.T) {
	for name, remove := range map[string]func(*laraveltest.Client, *fakeChargebee){
		"its own event": func(client *laraveltest.Client, _ *fakeChargebee) {
			body := strings.Replace(subscriptionCreated, "subscription_created", "subscription_deleted", 1)
			sendWebhook(client, "chargebee", "secret", body).AssertOK()
		},
		"its customer's deletion": func(client *laraveltest.Client, _ *fakeChargebee) {
			sendWebhook(client, "chargebee", "secret", customerDeleted).AssertOK()
		},
		"a late event": func(client *laraveltest.Client, fake *fakeChargebee) {
			fake.status = http.StatusNotFound
			sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, fake := newApp(t)
			ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")
			fake.subscription = activeSubscription
			sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
			fake.subscription = strings.NewReplacer("sub_1", "sub_2", "cb_ada", "cb_grace").Replace(activeSubscription)
			sendWebhook(client, "chargebee", "secret", strings.Replace(subscriptionCreated, "sub_1", "sub_2", 1)).AssertOK()

			remove(client, fake)

			got := subscriptions(t, client, ada)
			if len(got) != 1 || got[0].ChargebeeStatus != chargebee.SubscriptionStatusCancelled || got[0].EndsAt == nil {
				t.Errorf("got %+v, want one cancelled subscription with an end", got)
			}
			if other := subscriptions(t, client, grace); len(other) != 1 || other[0].ChargebeeStatus != chargebee.SubscriptionStatusActive {
				t.Errorf("another user's subscription changed: %+v", other)
			}
		})
	}
}

func TestValidSubscriptions(t *testing.T) {
	past, future := new(time.Now().Add(-time.Hour)), new(time.Now().Add(time.Hour))
	for _, test := range []struct {
		status chargebee.SubscriptionStatus
		endsAt *time.Time
		want   bool
	}{
		{chargebee.SubscriptionStatusActive, nil, true},
		{chargebee.SubscriptionStatusInTrial, nil, true},
		{chargebee.SubscriptionStatusNonRenewing, future, true},
		{chargebee.SubscriptionStatusNonRenewing, past, false}, // The webhook with its end is late.
		{chargebee.SubscriptionStatusCancelled, past, false},
		{chargebee.SubscriptionStatusPaused, nil, false},
		{chargebee.SubscriptionStatusFuture, nil, false},
		{"", nil, false},
	} {
		s := cashier.Subscription{ChargebeeStatus: test.status, EndsAt: test.endsAt}
		if got := s.Valid(); got != test.want {
			t.Errorf("got %v for %q ending at %v, want %v", got, test.status, test.endsAt, test.want)
		}
	}
}

func TestSubscriptionChecks(t *testing.T) {
	past, future := new(time.Now().Add(-time.Hour)), new(time.Now().Add(time.Hour))
	checks := map[string]func(cashier.Subscription) bool{
		"OnTrial":         cashier.Subscription.OnTrial,
		"HasExpiredTrial": cashier.Subscription.HasExpiredTrial,
		"Recurring":       cashier.Subscription.Recurring,
		"Cancelled":       cashier.Subscription.Cancelled,
		"OnGracePeriod":   cashier.Subscription.OnGracePeriod,
		"Ended":           cashier.Subscription.Ended,
		"Paused":          cashier.Subscription.Paused,
	}
	for _, test := range []struct {
		name                string
		status              chargebee.SubscriptionStatus
		trialEndsAt, endsAt *time.Time
		want                string // The checks that are true.
	}{
		{"active", chargebee.SubscriptionStatusActive, nil, nil, "Recurring"},
		{"active after a trial", chargebee.SubscriptionStatusActive, past, nil, "HasExpiredTrial Recurring"},
		{"in a trial", chargebee.SubscriptionStatusInTrial, future, nil, "OnTrial"},
		{"in a trial that's set to cancel", chargebee.SubscriptionStatusInTrial, future, future, "OnTrial Cancelled OnGracePeriod"},
		{"set to cancel", chargebee.SubscriptionStatusNonRenewing, nil, future, "Cancelled OnGracePeriod"},
		{"over, but its webhook is late", chargebee.SubscriptionStatusNonRenewing, nil, past, "Cancelled Ended"},
		{"cancelled", chargebee.SubscriptionStatusCancelled, nil, past, "Cancelled Ended"},
		{"cancelled in its trial, with its customer", chargebee.SubscriptionStatusCancelled, future, past, "Cancelled Ended"},
		{"paused", chargebee.SubscriptionStatusPaused, nil, nil, "Paused"},
		{"not started", chargebee.SubscriptionStatusFuture, future, nil, ""},
	} {
		s := cashier.Subscription{ChargebeeStatus: test.status, TrialEndsAt: test.trialEndsAt, EndsAt: test.endsAt}
		for name, check := range checks {
			if got, want := check(s), slices.Contains(strings.Fields(test.want), name); got != want {
				t.Errorf("%s: got %v for %s, want %v", test.name, got, name, want)
			}
		}
	}
}

func TestSubscribedToPrice(t *testing.T) {
	client, fake := newApp(t)
	ada := createUser(t, client, "cb_ada")
	fake.subscription = activeSubscription // To basic-monthly, with an addon.
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	assert := func(want bool, prices ...string) {
		t.Helper()
		if got, err := cashier.SubscribedToPrice(client.Context(), &ada, prices...); err != nil || got != want {
			t.Errorf("got %v, %v for %v, want %v", got, err, prices, want)
		}
	}

	assert(true, "basic-monthly")
	assert(true, "basic-yearly", "basic-monthly")
	assert(false, "pro-monthly")
	assert(false, "support-monthly")
	assert(false)

	sendWebhook(client, "chargebee", "secret", customerDeleted).AssertOK()
	assert(false, "basic-monthly")
}

func TestSubscribed(t *testing.T) {
	client, fake := newApp(t)
	ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")
	assert := func(user User, want bool) {
		t.Helper()
		got, err := cashier.Subscribed(client.Context(), &user)
		if err != nil || got != want {
			t.Errorf("got %v, %v for %s, want %v", got, err, user.Name, want)
		}
	}
	assert(ada, false)

	fake.subscription = activeSubscription
	sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
	assert(ada, true)
	assert(grace, false)

	// A newer subscription that's cancelled doesn't hide the active one.
	fake.subscription = strings.NewReplacer("sub_1", "sub_2", `"active"`, `"cancelled"`).Replace(activeSubscription)
	sendWebhook(client, "chargebee", "secret", strings.Replace(subscriptionCreated, "sub_1", "sub_2", 1)).AssertOK()
	assert(ada, true)

	sendWebhook(client, "chargebee", "secret", customerDeleted).AssertOK()
	assert(ada, false)
}

func TestFindingOnlyTheUsersOwnSubscription(t *testing.T) {
	client, _ := newApp(t)
	ada, grace := createUser(t, client, "cb_ada"), createUser(t, client, "cb_grace")
	mine := cashier.Subscription{UserID: ada.ID, ChargebeeID: "sub_1", ChargebeeStatus: "active", ChargebeePrice: "basic"}
	theirs := cashier.Subscription{UserID: grace.ID, ChargebeeID: "sub_2", ChargebeeStatus: "active", ChargebeePrice: "basic"}
	for _, s := range []*cashier.Subscription{&mine, &theirs} {
		if err := model.Create(client.Context(), s); err != nil {
			t.Fatal(err)
		}
	}

	got, err := cashier.FindSubscription(client.Context(), &ada, mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != mine.ID || got.ChargebeeID != "sub_1" {
		t.Errorf("got %+v, want Ada's", got)
	}

	for name, id := range map[string]int64{"someone else's": theirs.ID, "a missing one": theirs.ID + 1} {
		got, err := cashier.FindSubscription(client.Context(), &ada, id)
		if got != nil || !errors.Is(err, cashier.ErrSubscriptionNotFound) {
			t.Errorf("got %v, %v for %s, want ErrSubscriptionNotFound", got, err, name)
		}
		// So that web.Fail answers with a 404.
		if _, ok := errors.AsType[*db.NotFoundError](err); !ok {
			t.Errorf("the error for %s doesn't wrap the framework's not-found error", name)
		}
	}
}
