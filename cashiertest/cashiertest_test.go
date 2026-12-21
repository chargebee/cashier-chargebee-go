package cashiertest_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chargebee/chargebee-go/v4"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/cashier-chargebee-go/cashiertest"
)

type User struct {
	ID    int64
	Name  string
	Email string
	cashier.Billable
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (u *User) ChargebeeCustomer() *chargebee.CustomerCreateRequest {
	return &chargebee.CustomerCreateRequest{FirstName: u.Name, Email: u.Email}
}

// newApp starts an application whose Chargebee settings point nowhere, as an
// application's own tests would.
func newApp(t *testing.T) *laraveltest.Client {
	return laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver},
		Migrations: []db.Migration{{
			Name: "0001_01_01_000000_create_users_table",
			Run: func(ctx context.Context) error {
				return schema.Create(ctx, "users", func(table *schema.Blueprint) {
					table.ID()
					table.String("name")
					table.String("email")
					table.Timestamps()
				})
			},
		}},
		Packages: []laravel.Package{cashier.New[User]()},
	}, laraveltest.Env(map[string]string{
		"DATABASE_URL":             "sqlite::memory:",
		"QUEUE_CONNECTION":         "sync",
		"CHARGEBEE_SITE":           "test",
		"CHARGEBEE_DOMAIN":         "chargebee.invalid",
		"CHARGEBEE_API_KEY":        "test_key",
		"CASHIER_WEBHOOK_USERNAME": "chargebee",
		"CASHIER_WEBHOOK_PASSWORD": "secret",
	}), laraveltest.RefreshDatabase)
}

func createUser(t *testing.T, client *laraveltest.Client, name string) User {
	t.Helper()
	user := User{Name: name, Email: strings.ToLower(name) + "@example.com"}
	if err := model.Create(client.Context(), &user); err != nil {
		t.Fatal(err)
	}
	// The customer is created by a job, so load what it stored.
	user, err := model.Find[User](client.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestTheFakeCreatesCustomers(t *testing.T) {
	client := newApp(t)
	fake := cashiertest.New(t, client)

	ada, grace := createUser(t, client, "Ada"), createUser(t, client, "Grace")

	for user, want := range map[int64]string{ada.ID: "cus_test_1", grace.ID: "cus_test_2"} {
		found, err := model.Find[User](client.Context(), user)
		if err != nil {
			t.Fatal(err)
		}
		if found.ChargebeeID == nil || *found.ChargebeeID != want {
			t.Errorf("got chargebee_id %v, want %s", found.ChargebeeID, want)
		}
	}
	fake.AssertRequested("POST /api/v2/customers", func(r cashiertest.Request) bool {
		return r.Form.Get("email") == "ada@example.com"
	})
	if got, want := fake.Requests()[0].Header.Get("User-Agent"), "; Cashier-Go v"+cashier.Version; !strings.HasSuffix(got, want) {
		t.Errorf("got User-Agent %q, want it to end with %q", got, want)
	}
	if got := len(fake.Requests()); got != 2 {
		t.Errorf("got %d requests, want 2", got)
	}
}

func TestAWebhookSavesWhatTheFakeAnswers(t *testing.T) {
	client := newApp(t)
	fake := cashiertest.New(t, client)
	ada := createUser(t, client, "Ada")
	fake.Answer("GET /api/v2/subscriptions/{id}", `{"subscription":{"id":"sub_1","customer_id":"cus_test_1","status":"active",
		"subscription_items":[{"item_price_id":"basic-monthly","item_type":"plan","quantity":1}]}}`)

	fake.SendWebhook(chargebee.EventTypeSubscriptionCreated, `{"subscription":{"id":"sub_1"}}`).AssertOK()

	subscriptions, err := cashier.Subscriptions(client.Context(), &ada)
	if err != nil {
		t.Fatal(err)
	}
	if len(subscriptions) != 1 || subscriptions[0].ChargebeePrice != "basic-monthly" || !subscriptions[0].Valid() {
		t.Fatalf("got %+v", subscriptions)
	}

	fake.Answer("POST /api/v2/subscriptions/{id}/cancel_for_items", `{"subscription":{"id":"sub_1","customer_id":"cus_test_1",
		"status":"non_renewing","cancelled_at":4102444800,"subscription_items":[{"item_price_id":"basic-monthly","item_type":"plan","quantity":1}]}}`)
	if err := subscriptions[0].Cancel(client.Context()); err != nil {
		t.Fatal(err)
	}
	fake.AssertRequested("POST /api/v2/subscriptions/sub_1/cancel_for_items", func(r cashiertest.Request) bool {
		return r.Form.Get("end_of_term") == "true"
	})
	fake.AssertNotRequested("POST /api/v2/subscriptions/{id}/update_for_items")
	if !subscriptions[0].Cancelled() {
		t.Error("the subscription isn't cancelled")
	}
}

func TestARefusalReachesTheApplicationAsChargebeesError(t *testing.T) {
	client := newApp(t)
	fake := cashiertest.New(t, client)
	ada := createUser(t, client, "Ada")
	fake.Refuse("POST /api/v2/hosted_pages/checkout_new_for_items", &chargebee.Error{
		Msg:          "The coupon has expired.",
		Param:        "coupon_ids[0]",
		APIErrorCode: "invalid_request",
	})

	_, err := cashier.CheckoutURL(client.Context(), &ada, "https://example.com/dashboard", "basic-monthly")

	refusal, ok := errors.AsType[*chargebee.Error](err)
	if !ok {
		t.Fatalf("got %v, want a *chargebee.Error", err)
	}
	if refusal.HTTPStatusCode != http.StatusBadRequest || refusal.Msg != "The coupon has expired." || refusal.Param != "coupon_ids[0]" {
		t.Errorf("got %+v", refusal)
	}
}

func TestAnUnansweredRequestIsANotFound(t *testing.T) {
	client := newApp(t)
	cashiertest.New(t, client)

	_, err := cashier.From(client.Context()).Client().Subscription.Retrieve(&chargebee.SubscriptionRetrieveRequest{Id: "sub_1"})

	if refusal, ok := errors.AsType[*chargebee.Error](err); !ok || refusal.HTTPStatusCode != http.StatusNotFound {
		t.Errorf("got %v, want a 404", err)
	}
}

// recorder keeps the failures that a fake reports, so a test can check them.
type recorder struct {
	testing.TB
	failures []string
}

func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func TestAssertionsListTheRequests(t *testing.T) {
	client := newApp(t)
	test := &recorder{TB: t}
	fake := cashiertest.New(test, client)
	createUser(t, client, "Ada")

	fake.AssertRequested("POST /api/v2/subscriptions/{id}/cancel_for_items", nil)
	fake.AssertRequested("POST /api/v2/customers", func(r cashiertest.Request) bool { return r.Form.Get("email") == "grace@example.com" })
	fake.AssertNotRequested("POST /api/v2/customers")

	if len(test.failures) != 3 {
		t.Fatalf("got %d failures, want 3: %q", len(test.failures), test.failures)
	}
	for _, failure := range test.failures {
		if !strings.Contains(failure, "POST /api/v2/customers email=ada%40example.com") {
			t.Errorf("the failure doesn't list the request: %s", failure)
		}
	}
}
