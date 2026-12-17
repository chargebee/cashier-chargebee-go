package cashier_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/chargebee/cashier-chargebee-go"
)

// change is a call that changes a subscription in Chargebee.
type change func(ctx context.Context, s *cashier.Subscription) error

func TestSubscriptionChanges(t *testing.T) {
	end := time.Now().Add(240 * time.Hour).Truncate(time.Second)
	trial := fmt.Sprintf(`"status":"in_trial","trial_end":%d`, end.Unix())
	later := end.Add(time.Hour)

	for name, test := range map[string]struct {
		before string // The subscription's status, and any dates.
		after  string
		change change
		path   string
		form   string
		want   func(s cashier.Subscription) bool
	}{
		"cancel at": {
			`"status":"active"`, fmt.Sprintf(`"status":"active","cancelled_at":%d`, end.Unix()),
			func(ctx context.Context, s *cashier.Subscription) error {
				return cashier.CancelSubscriptionAt(ctx, s, end)
			},
			"cancel_for_items", fmt.Sprintf("cancel_at=%d&cancel_option=specific_date&credit_option_for_current_term_charges=none", end.Unix()),
			func(s cashier.Subscription) bool { return s.OnGracePeriod() && s.EndsAt.Equal(end) },
		},
		"extend trial": {
			trial, fmt.Sprintf(`"status":"in_trial","trial_end":%d`, later.Unix()),
			func(ctx context.Context, s *cashier.Subscription) error { return cashier.ExtendTrial(ctx, s, later) },
			"update_for_items", fmt.Sprintf("trial_end=%d", later.Unix()),
			func(s cashier.Subscription) bool { return s.OnTrial() && s.TrialEndsAt.Equal(later) },
		},
		"end trial": {
			trial, fmt.Sprintf(`"status":"active","trial_end":%d`, time.Now().Unix()),
			cashier.EndTrial,
			"update_for_items", "trial_end=0",
			func(s cashier.Subscription) bool { return s.HasExpiredTrial() && s.Recurring() },
		},
		"quantity": {
			`"status":"active"`, `"status":"active"`,
			func(ctx context.Context, s *cashier.Subscription) error { return cashier.UpdateQuantity(ctx, s, 5) },
			"update_for_items", "subscription_items[item_price_id][0]=basic&subscription_items[quantity][0]=5",
			func(s cashier.Subscription) bool { return s.Quantity == 5 && s.ChargebeePrice == "basic" },
		},
		"prorated quantity": {
			`"status":"active"`, `"status":"active"`,
			func(ctx context.Context, s *cashier.Subscription) error {
				return cashier.UpdateQuantity(ctx, s, 5, cashier.Prorate)
			},
			"update_for_items", "prorate=true&subscription_items[item_price_id][0]=basic&subscription_items[quantity][0]=5",
			func(s cashier.Subscription) bool { return s.Quantity == 5 },
		},
		"quantity without proration": {
			`"status":"active"`, `"status":"active"`,
			func(ctx context.Context, s *cashier.Subscription) error {
				return cashier.UpdateQuantity(ctx, s, 5, cashier.NoProrate)
			},
			"update_for_items", "prorate=false&subscription_items[item_price_id][0]=basic&subscription_items[quantity][0]=5",
			func(s cashier.Subscription) bool { return s.Quantity == 5 },
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, fake := newApp(t)
			ada := createUser(t, client, "cb_ada")
			answer := func(details string, quantity int) string {
				return fmt.Sprintf(`{"id":"sub_1","customer_id":"cb_ada",%s,"subscription_items":[{"item_price_id":"basic","item_type":"plan","quantity":%d}]}`, details, quantity)
			}
			fake.subscription = answer(test.before, 2)
			sendWebhook(client, "chargebee", "secret", subscriptionCreated).AssertOK()
			s := subscriptions(t, client, ada)[0]
			before := s

			fake.status = http.StatusInternalServerError
			if err := test.change(client.Context(), &s); err == nil {
				t.Error("got no error when Chargebee failed")
			}
			if got := subscriptions(t, client, ada)[0]; got.ChargebeeStatus != before.ChargebeeStatus || got.Quantity != 2 || got.Cancelled() {
				t.Errorf("a failure changed the subscription: %+v", got)
			}

			fake.status = http.StatusOK
			fake.subscription = answer(test.after, 5)
			if err := test.change(client.Context(), &s); err != nil {
				t.Fatal(err)
			}
			last := len(fake.requests) - 1
			if path := fake.requests[last].URL.Path; path != "/api/v2/subscriptions/sub_1/"+test.path {
				t.Errorf("got a request to %s", path)
			}
			if got, _ := url.QueryUnescape(fake.forms[last].Encode()); got != test.form {
				t.Errorf("got %s, want %s", got, test.form)
			}
			for which, got := range map[string]cashier.Subscription{"given": s, "stored": subscriptions(t, client, ada)[0]} {
				if !test.want(got) {
					t.Errorf("the %s subscription is %+v", which, got)
				}
			}
		})
	}
}

func TestTrialsThatCannotChange(t *testing.T) {
	client, fake := newApp(t)
	past, future := new(time.Now().Add(-time.Hour)), new(time.Now().Add(time.Hour))
	for name, s := range map[string]cashier.Subscription{
		"never had one": {ChargebeeStatus: "active"},
		"over":          {ChargebeeStatus: "active", TrialEndsAt: past},
		"set to cancel": {ChargebeeStatus: "in_trial", TrialEndsAt: future, EndsAt: future},
	} {
		if cashier.ExtendTrial(client.Context(), &s, *future) == nil || cashier.EndTrial(client.Context(), &s) == nil {
			t.Errorf("%s: got no error", name)
		}
	}
	if cashier.ExtendTrial(client.Context(), &cashier.Subscription{ChargebeeStatus: "in_trial", TrialEndsAt: future}, *past) == nil {
		t.Error("got no error for an end in the past")
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}
}
