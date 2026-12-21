---
name: cashier-chargebee-go-testing
description: Tests the billing code of a Laravel for Go application that uses github.com/chargebee/cashier-chargebee-go, with the cashiertest package's fake Chargebee. Use when adding or changing tests for checkout, subscriptions, invoices, the billing portal, customers, or Chargebee webhooks, or when a test would otherwise call a real Chargebee site.
---

# Testing billing with cashiertest

`cashiertest` replaces Chargebee with a fake in an application's tests, so they need no Chargebee site. Load the
`cashier-chargebee-go` skill for the package itself, and the framework's testing skill for tests in general.

## Rules

1. **Never call a real site from a test.** Keep `CHARGEBEE_DOMAIN` pointing nowhere, such as `chargebee.invalid`, in the
   test environment, and install the fake in every test whose code calls Chargebee.
2. **Test the application, not the package.** Check what the application asks Chargebee for and what it does with the
   answer. Don't test that the package saves a subscription or parses an event.
3. **Answer only what the test needs.** Anything unanswered gets a 404, which the application sees as Chargebee refusing.
   Its log, shown when the test fails, names each such request.
4. **Check ownership.** For each route that changes a subscription or invoice, test that another user gets a 404 and that
   nothing reached Chargebee.

## Setting up

```go
import "github.com/chargebee/cashier-chargebee-go/cashiertest"

func TestUsersCancelTheirOwnSubscriptions(t *testing.T) {
	client := tests.New(t)
	fake := cashiertest.New(t, client)
	fake.Answer("POST /api/v2/subscriptions/{id}/cancel_for_items",
		`{"subscription":{"id":"sub_1","status":"non_renewing","cancelled_at":4102444800}}`)
	...
}
```

- Name it `fake`: `chargebee` is the SDK's package, which tests need for event types and `chargebee.Error`.
- It lasts until the test ends. Install it before anything that calls Chargebee, such as creating users.
- Users that a test creates without a `ChargebeeID` get a customer from the fake: `cus_test_1`, `cus_test_2`, and so on.
  The ID is stored by a job, so load the user again to see it. Give users a `ChargebeeID` in the factory when the test
  doesn't care.
- The webhook needs `CASHIER_WEBHOOK_USERNAME` and `CASHIER_WEBHOOK_PASSWORD` in the test environment.

## Answering

A pattern is a method and a path, as for `http.ServeMux`. Answers are written as Chargebee would send them.

| Method | Use |
| --- | --- |
| `fake.Answer(pattern, body)` | A 200 with the JSON body. A later answer for the same pattern replaces it. |
| `fake.Refuse(pattern, &chargebee.Error{...})` | Chargebee refusing, as a 400 unless `HTTPStatusCode` says otherwise |
| `fake.Handle(pattern, handler)` | An answer that depends on the request, such as on a coupon code |

The more specific pattern answers, so `GET /api/v2/coupons/WELCOME` can answer one coupon and `GET /api/v2/coupons/{id}`
refuse the rest.

What each call of the package asks Chargebee for:

| The package's call | Pattern | Answer with |
| --- | --- | --- |
| Creating a user, `CreateAsCustomer` | `POST /api/v2/customers` | Answered already |
| `SyncCustomer` | `POST /api/v2/customers/{id}` | `{"customer":{"id":"cb_ada"}}` |
| `CheckoutURL`, `Checkout` | `POST /api/v2/hosted_pages/checkout_new_for_items` | `{"hosted_page":{"url":"https://..."}}` |
| `BillingPortalURL` | `POST /api/v2/portal_sessions` | `{"portal_session":{"access_url":"https://..."}}` |
| The payment page | `POST /api/v2/hosted_pages/collect_now` | `{"hosted_page":{"url":"https://..."}}` |
| `Cancel`, `CancelAt`, `CancelNow` | `POST /api/v2/subscriptions/{id}/cancel_for_items` | `{"subscription":{...}}` |
| `RemoveScheduledCancellation` | `POST /api/v2/subscriptions/{id}/remove_scheduled_cancellation` | `{"subscription":{...}}` |
| `UpdateQuantity`, `ExtendTrial`, `EndTrial` | `POST /api/v2/subscriptions/{id}/update_for_items` | `{"subscription":{...}}` |
| `Swap` | `GET /api/v2/item_prices/{id}`, then `update_for_items` | `{"item_price":{"id":"pro","pricing_model":"flat_fee"}}` |
| `AddPrice` | `GET /api/v2/item_prices/{id}`, then `update_for_items` | `{"item_price":{"id":"support","item_type":"addon","pricing_model":"per_unit"}}` |
| `UpdateItemQuantity` | `POST /api/v2/subscriptions/{id}/update_for_items` | `{"subscription":{...}}` |
| `RemovePrice` | `GET /api/v2/subscriptions/{id}`, then `update_for_items` | The subscription with every item, then without the removed one |
| `UpcomingInvoice` | `GET /api/v2/subscriptions/{id}/renewal_estimate` | `{"estimate":{"subscription_estimate":{"next_billing_at":...},"invoice_estimate":{"amount_due":...}}}` |
| `InvoicePrice`, `Tab.Invoice` | `POST /api/v2/invoices/create_for_charge_items_and_charges` | `{"invoice":{"id":"1","status":"paid"}}` |
| `Invoices` | `GET /api/v2/invoices` | `{"list":[{"invoice":{...}}]}` |
| `InvoicePDFURL` | `GET /api/v2/invoices/{id}`, then `POST /api/v2/invoices/{id}/pdf` | `{"invoice":{"id":"1","customer_id":"cb_ada"}}`, then `{"download":{"download_url":"https://..."}}` |
| A `subscription_` event | `GET /api/v2/subscriptions/{id}` | `{"subscription":{...}}` |
| `customer_changed` | `GET /api/v2/customers/{id}` | `{"customer":{...}}` |

A subscription that a webhook saves needs its `id`, `customer_id` (the user's `ChargebeeID`), `status`, and
`subscription_items` with one `"item_type":"plan"`. Add `trial_end` and `cancelled_at`, as Unix times, when the test needs
them.

Every entry in `subscription_items` is saved as a `cashier.SubscriptionItem`, so add `"item_type":"addon"` ones to test code
that checks addons. A `cashier.Subscription` that a test creates with `model.Create` has no items: create its
`cashier.SubscriptionItem` rows too, or save it with `SendWebhook`.

- **Cancelling and resuming** save only the answer's `status` and `cancelled_at`.
- **An `update_for_items` answer** replaces the plan, quantity, trial, and items too, so give the whole subscription, or the
  saved plan becomes empty and its addons are deleted.

## Checking what the application asked for

```go
fake.AssertRequested("POST /api/v2/subscriptions/sub_1/cancel_for_items", func(r cashiertest.Request) bool {
	return r.Form.Get("end_of_term") == "true"
})
fake.AssertNotRequested("/api/v2/subscriptions/") // Nothing reached a subscription, whatever the method.
```

- `r.Form` holds the request's parameters as Chargebee gets them, such as `subscription_items[item_price_id][0]`. Pass
  `nil` to match any request.
- A failure lists every request the fake got, with its parameters.
- `fake.Requested(pattern)` returns the matching requests in order, to count them or check the last:
  `requests[len(requests)-1].Form.Get("redirect_url")`.
- A pattern without a method matches every method, and one ending in `/` matches everything under it.

## Webhooks

```go
fake.Answer("GET /api/v2/subscriptions/{id}", `{"subscription":{"id":"sub_1","customer_id":"cb_ada","status":"active",
	"subscription_items":[{"item_price_id":"pro","item_type":"plan","quantity":1}]}}`)

fake.SendWebhook(chargebee.EventTypeSubscriptionCreated, `{"subscription":{"id":"sub_1"}}`).AssertOK()
```

`SendWebhook` sends an event with the webhook's credentials and returns the response. Its second argument is the event's
`content`. Like the real webhook, the package then retrieves what changed, so answer that first.

## Chargebee failing

- **Refusing:** `fake.Refuse(pattern, &chargebee.Error{Msg: "expired", Param: "coupon_ids[0]", APIErrorCode: "invalid_request"})`.
  The application gets it as a `*chargebee.Error`, as it would from Chargebee.
- **Down:** don't install the fake. With `CHARGEBEE_DOMAIN` pointing nowhere, every call fails to connect.
- **A 500:** `fake.Refuse(pattern, &chargebee.Error{HTTPStatusCode: 500, Type: chargebee.OperationFailedError})`.

For each route, cover the user's own record, someone else's (a 404 and `fake.AssertNotRequested`), a guest, invalid
input, and Chargebee refusing (the message the user sees, and nothing saved).
