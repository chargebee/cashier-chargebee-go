// Package cashiertest replaces Chargebee with a fake in the tests of an
// application that uses cashier, so they need no Chargebee site.
//
// Install a fake on a test client with [New], tell it how to answer the calls
// that the test makes, then check what the application asked for:
//
//	func TestUsersCancelTheirSubscription(t *testing.T) {
//		client := tests.New(t)
//		fake := cashiertest.New(t, client)
//		fake.Answer("POST /api/v2/subscriptions/{id}/cancel_for_items",
//			`{"subscription":{"id":"sub_1","status":"non_renewing","cancelled_at":4102444800}}`)
//
//		client.ActingAs(&user).Post("/subscriptions/1/cancel", nil).AssertRedirect("/dashboard")
//
//		fake.AssertRequested("POST /api/v2/subscriptions/sub_1/cancel_for_items", func(r cashiertest.Request) bool {
//			return r.Form.Get("end_of_term") == "true"
//		})
//	}
package cashiertest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/chargebee/cashier-chargebee-go"
	"github.com/chargebee/cashier-chargebee-go/internal/hook"
)

// Fake is a Chargebee that answers what its test tells it to, and records
// every request. Create and install one with [New]. It's safe for concurrent
// use.
type Fake struct {
	t      testing.TB
	client *laraveltest.Client

	mu        sync.Mutex
	answers   map[string]http.Handler
	requests  []Request
	customers int
	events    int
}

// Request is a request that the application made to Chargebee.
type Request struct {
	Method string
	// Path is the whole path, such as /api/v2/customers.
	Path string
	// Form holds the request's parameters, from its body or its query.
	Form   url.Values
	Header http.Header
}

// New makes the application that client tests talk to a fake Chargebee until
// the test ends, and returns the fake.
//
// Until it's told otherwise, the fake creates customers, giving each an ID
// such as cus_test_1, and answers every other request with a 404. It logs each
// request that it has no answer for.
func New(t testing.TB, client *laraveltest.Client) *Fake {
	t.Helper()
	f := &Fake{t: t, client: client, answers: map[string]http.Handler{}}
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)

	// The SDK builds the host as <site>.<domain>.
	site, domain, _ := strings.Cut(strings.TrimPrefix(server.URL, "http://"), ".")
	hook.SetClient(cashier.From(client.Context()), chargebee.NewClient(&chargebee.ClientConfig{
		ApiKey:          "test_key",
		SiteName:        site,
		ChargebeeDomain: domain,
		Protocol:        "http",
		UserAgentSuffix: hook.UserAgentSuffix,
	}))

	return f
}

// Answer answers requests that match pattern with body and a 200. A pattern is
// a method and a path, as for [http.ServeMux], such as
// "GET /api/v2/subscriptions/{id}". Write body as Chargebee would, such as
// {"subscription":{...}}.
//
// A later answer for the same pattern replaces the earlier one. When two
// patterns match, the more specific one answers.
func (f *Fake) Answer(pattern, body string) {
	f.t.Helper()
	f.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, body)
	}))
}

// Refuse answers requests that match pattern with err, as Chargebee does when
// it refuses a request. Its HTTPStatusCode is 400 if it's zero, and its Type
// is invalid_request if it's empty:
//
//	fake.Refuse("POST /api/v2/subscriptions/{id}/update_for_items", &chargebee.Error{
//		Msg:          "The coupon has expired.",
//		Param:        "coupon_ids[0]",
//		APIErrorCode: "invalid_request",
//	})
func (f *Fake) Refuse(pattern string, err *chargebee.Error) {
	f.t.Helper()
	refusal := *err
	if refusal.HTTPStatusCode == 0 {
		refusal.HTTPStatusCode = http.StatusBadRequest
	}
	if refusal.Type == "" {
		refusal.Type = chargebee.InvalidRequestError
	}
	body, marshalErr := json.Marshal(refusal)
	if marshalErr != nil {
		f.t.Fatalf("cashiertest: encoding the refusal: %v", marshalErr)
	}
	f.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(refusal.HTTPStatusCode)
		w.Write(body)
	}))
}

// Handle answers requests that match pattern with handler, for an answer that
// depends on the request. The handler gets the request with its body intact,
// and the response's Content-Type is already JSON.
func (f *Fake) Handle(pattern string, handler http.Handler) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	answers := make(map[string]http.Handler, len(f.answers)+1)
	for p, h := range f.answers {
		answers[p] = h
	}
	answers[pattern] = handler
	if _, err := newMux(answers); err != nil {
		f.t.Fatalf("cashiertest: can't answer %q: %v", pattern, err)
	}
	f.answers = answers
}

// Requests returns every request that the application has made to the fake,
// in order.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.requests...)
}

// Requested returns the requests that match pattern, in order.
func (f *Fake) Requested(pattern string) []Request {
	f.t.Helper()
	mux, err := newMux(map[string]http.Handler{pattern: http.NotFoundHandler()})
	if err != nil {
		f.t.Fatalf("cashiertest: %q isn't a pattern: %v", pattern, err)
	}
	var matched []Request
	for _, r := range f.Requests() {
		if _, found := mux.Handler(&http.Request{Method: r.Method, URL: &url.URL{Path: r.Path}, Host: "chargebee"}); found != "" {
			matched = append(matched, r)
		}
	}

	return matched
}

// AssertRequested fails the test unless a request matches pattern and, if
// match isn't nil, match returns true for it.
func (f *Fake) AssertRequested(pattern string, match func(Request) bool) {
	f.t.Helper()
	requests := f.Requested(pattern)
	for _, r := range requests {
		if match == nil || match(r) {
			return
		}
	}
	if len(requests) == 0 {
		f.t.Errorf("cashiertest: nothing requested %s. The requests were:\n%s", pattern, f.list())
	} else {
		f.t.Errorf("cashiertest: none of the %d requests for %s matched. The requests were:\n%s", len(requests), pattern, f.list())
	}
}

// AssertNotRequested fails the test if a request matches pattern.
func (f *Fake) AssertNotRequested(pattern string) {
	f.t.Helper()
	if requests := f.Requested(pattern); len(requests) > 0 {
		f.t.Errorf("cashiertest: got %d requests for %s, want none. The requests were:\n%s", len(requests), pattern, f.list())
	}
}

// SendWebhook sends the application an event from Chargebee, with the
// webhook's credentials, and returns the response. content is the event's
// content, such as {"subscription":{"id":"sub_1"}}.
//
// Like Chargebee, the package then retrieves what changed, so answer that
// request first:
//
//	fake.Answer("GET /api/v2/subscriptions/{id}", `{"subscription":{...}}`)
//	fake.SendWebhook(chargebee.EventTypeSubscriptionCreated, `{"subscription":{"id":"sub_1"}}`).AssertOK()
func (f *Fake) SendWebhook(eventType chargebee.EventType, content string) *webtest.Response {
	f.t.Helper()
	path, username, password := hook.Webhook(cashier.From(f.client.Context()))
	if username == "" || password == "" {
		f.t.Fatal("cashiertest: set CASHIER_WEBHOOK_USERNAME and CASHIER_WEBHOOK_PASSWORD for the test's application, or it refuses every webhook")
	}
	f.mu.Lock()
	f.events++
	id := f.events
	f.mu.Unlock()

	event := fmt.Sprintf(`{"id":"ev_test_%d","api_version":"v2","event_type":%q,"content":%s}`, id, eventType, content)
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(event))
	r.Header.Set("Content-Type", "application/json")
	r.SetBasicAuth(username, password)

	return f.client.Do(r)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	for key, values := range r.URL.Query() {
		form[key] = append(form[key], values...)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	f.mu.Lock()
	f.requests = append(f.requests, Request{Method: r.Method, Path: r.URL.Path, Form: form, Header: r.Header.Clone()})
	mux, _ := newMux(f.answers)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if handler, pattern := mux.Handler(r); pattern != "" {
		handler.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/v2/customers" {
		f.createCustomer(w, form)
		return
	}

	f.t.Logf("cashiertest: nothing answers %s %s, so it got a 404", r.Method, r.URL.Path)
	w.WriteHeader(http.StatusNotFound)
	json.NewEncoder(w).Encode(chargebee.Error{
		HTTPStatusCode: http.StatusNotFound,
		Msg:            "cashiertest: nothing answers " + r.Method + " " + r.URL.Path,
		APIErrorCode:   "resource_not_found",
		Type:           chargebee.InvalidRequestError,
	})
}

func (f *Fake) createCustomer(w http.ResponseWriter, form url.Values) {
	f.mu.Lock()
	f.customers++
	id := fmt.Sprintf("cus_test_%d", f.customers)
	f.mu.Unlock()

	customer := map[string]string{"id": id, "object": "customer"}
	for _, field := range []string{"first_name", "last_name", "email", "company", "phone"} {
		if value := form.Get(field); value != "" {
			customer[field] = value
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"customer": customer})
}

func (f *Fake) list() string {
	var b strings.Builder
	for _, r := range f.Requests() {
		fmt.Fprintf(&b, "\t%s %s %s\n", r.Method, r.Path, r.Form.Encode())
	}
	if b.Len() == 0 {
		return "\t(none)\n"
	}

	return b.String()
}

// newMux returns a mux with the answers, or an error if a pattern is invalid
// or conflicts with another.
func newMux(answers map[string]http.Handler) (mux *http.ServeMux, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	mux = http.NewServeMux()
	for pattern, handler := range answers {
		mux.Handle(pattern, handler)
	}

	return mux, nil
}
