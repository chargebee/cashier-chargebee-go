package cashier_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chargebee/chargebee-go/v4"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/schema"

	"github.com/chargebee/cashier-chargebee-go"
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

// fakeChargebee records the requests it receives and answers with status.
type fakeChargebee struct {
	mu           sync.Mutex
	status       int
	customer     string
	subscription string
	estimate     string
	pricing      string            // The pricing model of every item price.
	itemType     string            // The type of every item price, if set.
	updated      string            // The subscription that update_for_items answers with, if set.
	refusal      string            // The body of a 400 response to every request, if set.
	env          map[string]string // Settings that connect an application to it.
	requests     []*http.Request
	forms        []url.Values
}

func (f *fakeChargebee) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	f.requests = append(f.requests, r)
	f.forms = append(f.forms, form)

	w.Header().Set("Content-Type", "application/json")
	if f.refusal != "" {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, f.refusal)
		return
	}
	w.WriteHeader(f.status)
	if f.status == http.StatusNotFound {
		io.WriteString(w, `{"message":"not found","type":"invalid_request","api_error_code":"resource_not_found","http_status_code":404}`)
		return
	}
	if f.status != http.StatusOK {
		io.WriteString(w, `{"message":"down","type":"operation_failed","api_error_code":"internal_error","http_status_code":500}`)
		return
	}
	if r.URL.Path == "/api/v2/hosted_pages/checkout_new_for_items" {
		io.WriteString(w, `{"hosted_page":{"url":"https://acme-test.chargebee.com/pages/v4/abc"}}`)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v2/item_prices/") {
		io.WriteString(w, `{"item_price":{"pricing_model":"`+f.pricing+`","item_type":"`+f.itemType+`"}}`)
		return
	}
	if f.updated != "" && strings.HasSuffix(r.URL.Path, "/update_for_items") {
		io.WriteString(w, `{"subscription":`+f.updated+`}`)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/renewal_estimate") {
		io.WriteString(w, `{"estimate":`+f.estimate+`}`)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v2/subscriptions/") {
		io.WriteString(w, `{"subscription":`+f.subscription+`}`)
		return
	}
	switch r.URL.Path {
	case "/api/v2/hosted_pages/collect_now":
		io.WriteString(w, `{"hosted_page":{"url":"https://acme-test.chargebee.com/pages/v3/abc/collect_now"}}`)
		return
	case "/api/v2/invoices":
		io.WriteString(w, `{"list":[{"invoice":{"id":"inv_2","total":70000}},{"invoice":{"id":"inv_1"}}]}`)
		return
	case "/api/v2/invoices/inv_1":
		io.WriteString(w, `{"invoice":{"id":"inv_1","customer_id":"cb_ada"}}`)
		return
	case "/api/v2/invoices/create_for_charge_items_and_charges":
		io.WriteString(w, `{"invoice":{"id":"inv_3","customer_id":"cb_123","status":"paid","total":45000}}`)
		return
	case "/api/v2/invoices/inv_1/pdf":
		io.WriteString(w, `{"download":{"download_url":"https://acme-test.chargebee.com/invoice.pdf"}}`)
		return
	}
	if r.URL.Path == "/api/v2/portal_sessions" {
		io.WriteString(w, `{"portal_session":{"access_url":"https://acme-test.chargebee.com/portal/access/abc"}}`)
		return
	}
	io.WriteString(w, `{"customer":`+f.customer+`}`)
}

func newApp(t testing.TB, with ...laraveltest.Option) (*laraveltest.Client, *fakeChargebee) {
	t.Helper()

	return newAppWithMigrations(t, nil, with...)
}

// newAppWithMigrations runs the migrations as well as the users table's and the
// package's, in the order of their names.
func newAppWithMigrations(t testing.TB, migrations []db.Migration, with ...laraveltest.Option) (*laraveltest.Client, *fakeChargebee) {
	t.Helper()

	fake := &fakeChargebee{status: http.StatusOK, pricing: "per_unit", customer: `{"id":"cb_123","email":"ada@example.com"}`}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	// The SDK builds the host as <site>.<domain>.
	site, domain, _ := strings.Cut(strings.TrimPrefix(server.URL, "http://"), ".")

	fake.env = map[string]string{
		"DATABASE_URL":             "sqlite::memory:",
		"QUEUE_CONNECTION":         "sync",
		"CHARGEBEE_SITE":           site,
		"CHARGEBEE_DOMAIN":         domain,
		"CHARGEBEE_PROTOCOL":       "http",
		"CHARGEBEE_API_KEY":        "test_key",
		"CASHIER_WEBHOOK_USERNAME": "chargebee",
		"CASHIER_WEBHOOK_PASSWORD": "secret",
	}
	with = append([]laraveltest.Option{laraveltest.Env(fake.env), laraveltest.RefreshDatabase}, with...)

	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver},
		Migrations: append([]db.Migration{{
			Name: "0001_01_01_000000_create_users_table",
			Run: func(ctx context.Context) error {
				return schema.Create(ctx, "users", func(table *schema.Blueprint) {
					table.ID()
					table.String("name")
					table.String("email")
					table.Timestamps()
				})
			},
		}}, migrations...),
		Packages: []laravel.Package{cashier.New[User]()},
	}, with...)

	return client, fake
}

func stored(t testing.TB, ctx context.Context, id int64) User {
	t.Helper()
	user, err := model.Find[User](ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestCreatingAUserCreatesAChargebeeCustomer(t *testing.T) {
	client, fake := newApp(t)
	ctx := client.Context()

	user := User{Name: "Ada", Email: "ada@example.com"}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatal(err)
	}

	if len(fake.requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(fake.requests))
	}
	r, form := fake.requests[0], fake.forms[0]
	if r.Method != "POST" || r.URL.Path != "/api/v2/customers" {
		t.Errorf("got %s %s", r.Method, r.URL.Path)
	}
	if got, want := r.Header.Get("Authorization"), "Basic "+base64.StdEncoding.EncodeToString([]byte("test_key")); got != want {
		t.Errorf("got Authorization %q, want %q", got, want)
	}
	if got, want := r.Header.Get("User-Agent"), "; Cashier-Go v"+cashier.Version; !strings.HasSuffix(got, want) {
		t.Errorf("got User-Agent %q, want it to end with %q", got, want)
	}
	if form.Get("first_name") != "Ada" || form.Get("email") != "ada@example.com" {
		t.Errorf("got form %v", form)
	}
	if got := stored(t, ctx, user.ID); got.ChargebeeID == nil || *got.ChargebeeID != "cb_123" {
		t.Errorf("got chargebee_id %v, want cb_123", got.ChargebeeID)
	}
}

func TestAUserWithAChargebeeIDIsNotCreatedAgain(t *testing.T) {
	client, fake := newApp(t)

	user := User{Name: "Ada", Email: "ada@example.com", Billable: cashier.Billable{ChargebeeID: new("imported")}}
	if err := model.Create(client.Context(), &user); err != nil {
		t.Fatal(err)
	}
	if _, err := cashier.CreateAsCustomer(client.Context(), &user); !errors.Is(err, cashier.ErrCustomerAlreadyCreated) {
		t.Errorf("got %v, want ErrCustomerAlreadyCreated", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}
}

func TestARolledBackUserIsNotCreatedInChargebee(t *testing.T) {
	client, fake := newApp(t)

	rollback := errors.New("rollback")
	err := db.Transaction(client.Context(), func(ctx context.Context) error {
		if err := model.Create(ctx, &User{Name: "Ada", Email: "ada@example.com"}); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("got %d requests, want none", len(fake.requests))
	}
}

func TestRetriesReuseTheIdempotencyKey(t *testing.T) {
	client, fake := newApp(t)
	ctx := client.Context()
	queued := queuetest.New(client)

	user := User{Name: "Ada", Email: "ada@example.com"}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatal(err)
	}
	pushed := queued.Pushed[cashier.CreateCustomer[User]]()
	if len(pushed) != 1 {
		t.Fatalf("got %d jobs, want 1", len(pushed))
	}

	fake.status = http.StatusInternalServerError
	client.Attempt(pushed[0].Job)
	if got := stored(t, ctx, user.ID); got.HasChargebeeID() {
		t.Error("a failed attempt stored a chargebee_id")
	}
	fake.status = http.StatusOK
	client.Attempt(pushed[0].Job).AssertSucceeded()

	if len(fake.requests) != 2 {
		t.Fatalf("got %d requests, want 2", len(fake.requests))
	}
	first := fake.requests[0].Header.Get("chargebee-idempotency-key")
	second := fake.requests[1].Header.Get("chargebee-idempotency-key")
	if first == "" || first != second {
		t.Errorf("got idempotency keys %q and %q, want the same one", first, second)
	}
	if got := stored(t, ctx, user.ID); !got.HasChargebeeID() {
		t.Error("the retry stored no chargebee_id")
	}
}

func TestMissingCredentialsStopTheApplication(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{cashier.New[User]()},
	})
	if err == nil || !strings.Contains(err.Error(), "CHARGEBEE_SITE") {
		t.Fatalf("got %v, want an error naming CHARGEBEE_SITE", err)
	}
}
