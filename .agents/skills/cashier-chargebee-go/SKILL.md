---
name: cashier-chargebee-go
description: Adds Chargebee billing to Laravel for Go applications with github.com/chargebee/cashier-chargebee-go. Use when working with customers, checkout, plans, trials, coupons, subscriptions, invoices, payments, the billing portal, or Chargebee webhooks in a Go app that imports this package, or when porting code from Cashier for PHP.
---

# Cashier for Chargebee (Laravel for Go)

The package is `cashier`, for the official Laravel for Go (`go.laravel.com`), not Goravel. `chargebee` below is the SDK,
`github.com/chargebee/chargebee-go/v4`, and needs Product Catalog 2.0 (item prices, not `plan_id`).

Never guess its API from Cashier for PHP: the names and behaviour differ. Check the installed version:

```shell
go doc -all github.com/chargebee/cashier-chargebee-go
cat "$(go list -m -f '{{.Dir}}' github.com/chargebee/cashier-chargebee-go)/DOCUMENTATION.md"
```

## Rules

1. **Check ownership.** A subscription's methods don't check whose it is. Load the one a request names with
   `cashier.FindSubscription(ctx, user, id)`, which only finds the user's own. Never load it by the ID alone.
2. **Only sell allowed plans.** Check an item price ID from the browser against your own list before a checkout or swap.
3. **Check `cashier.Subscribed` before a checkout.** Each checkout starts another subscription.
4. **Webhooks decide access, not the return URL.** Anyone can visit the URL. A new subscription is saved when its webhook
   arrives, often seconds later, so a page may need to poll.
5. **Don't store links.** Create one for each visit and redirect to it. With Inertia, use `inertia.Location(link)`.
6. **Local or remote:** `Subscriptions`, `Subscribed`, and `SubscribedToPrice` read the database. Everything else that
   returns an error calls Chargebee, so handle failures, and load slow parts such as invoices with `inertia.Defer`.
7. **Amounts** are in the currency's smallest unit, such as cents.
8. **Don't call Chargebee about one customer in parallel.** It answers `429`.

## Set up

1. `go get github.com/chargebee/cashier-chargebee-go`
2. In `.env`. The app doesn't start without the first two, and every webhook gets a `401` without the last two:

   ```ini
   CHARGEBEE_SITE=acme-test
   CHARGEBEE_API_KEY=
   CHARGEBEE_REGION=us
   CASHIER_WEBHOOK_USERNAME=chargebee
   CASHIER_WEBHOOK_PASSWORD=
   ```

   The region is `us`, `eu`, or `au`. Only `cashier:listen-webhook` uses it.
3. In `bootstrap/app.go`: `Packages: []laravel.Package{cashier.New[models.User]()},`. For a table other than `users`:
   `cashier.New[models.Team](func(cfg *cashier.Config) { cfg.Table = "teams" })`
4. Make the model billable, as below. It needs an `int64` ID.
5. `laravel migrate` adds `chargebee_id` to the table, and creates `subscriptions`. Don't write these migrations yourself.
6. Run a queue worker (`laravel dev` starts one). It creates the customers.

```go
// models/user.go
type User struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Phone string  `json:"phone"`
	Tier  *string `json:"tier"`
	cashier.Billable
}

// Required. Sent when the customer is created, and by cashier.SyncCustomer.
func (u *User) ChargebeeCustomer() *chargebee.CustomerCreateRequest {
	return &chargebee.CustomerCreateRequest{FirstName: u.Name, Email: u.Email, Phone: u.Phone}
}

// Optional: custom fields, which must exist in Chargebee. It ignores unknown
// names without an error. An empty value clears the field, so leave out nil.
func (u *User) ChargebeeCustomFields() map[string]string {
	if u.Tier == nil {
		return nil
	}

	return map[string]string{"cf_tier": *u.Tier}
}

// Optional: the columns to update when the customer changes in Chargebee.
// Including email lets anyone who edits customers there change a login.
func (u *User) FromChargebeeCustomer(customer *chargebee.Customer) db.Values {
	return db.Values{"phone": customer.Phone, "tier": customer.CustomFields.Get("cf_tier")}
}

var (
	_ cashier.CustomFielder    = (*User)(nil)
	_ cashier.CustomerReceiver = (*User)(nil)
)
```

## Customers

- `model.Create` queues a job that creates the customer, so `ChargebeeID` is nil for a moment. `db.Table` inserts, and
  seeders with `WithoutEvents`, don't create one.
- `cashier.CreateAsCustomer(ctx, &user)` is for users from before the package was installed.
- `cashier.SyncCustomer(ctx, &user)` sends changes. Nothing syncs by itself, so call it after `model.Update`.
- `SyncCustomer` doesn't send billing addresses or VAT numbers. Use the SDK's `Customer.UpdateBillingInfo`.
- When a customer is deleted in Chargebee, the user stays. Their `chargebee_id` becomes null, and their subscriptions
  `cancelled`.

## Checkout, trials, and coupons

```go
// Subscribe opens Chargebee's checkout for a plan.
func Subscribe(r *web.Request) *web.Response {
	var form struct {
		Plan   string `json:"plan"`
		Coupon string `json:"coupon"`
	}
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}
	if !slices.Contains(plansForSale, form.Plan) {
		return web.Abort(http.StatusNotFound)
	}

	user := models.CurrentUser(r)
	subscriptions, err := cashier.Subscriptions(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if slices.ContainsFunc(subscriptions, cashier.Subscription.Valid) {
		return web.RedirectRoute("dashboard") // They're subscribed.
	}

	returnURL, err := urls.Route(r, "dashboard")
	if err != nil {
		return web.Fail(err)
	}
	checkout := cashier.Checkout{ItemPriceIDs: []string{form.Plan}, ReturnURL: returnURL}
	if len(subscriptions) == 0 { // Nothing else stops a second trial.
		checkout.TrialEnd = time.Now().AddDate(0, 0, 14)
	}
	if form.Coupon != "" {
		checkout.CouponIDs = []string{form.Coupon}
	}

	link, err := checkout.URL(r, user)
	switch {
	case errors.Is(err, cashier.ErrInvalidCoupon): // Unknown, expired, used up, or not for this plan.
		inertia.Flash(r, "checkoutError", "That coupon doesn't work for this plan.")
		return web.RedirectRoute("plans")
	case errors.Is(err, cashier.ErrCustomerNotFound): // The job hasn't run yet.
		inertia.Flash(r, "checkoutError", "Try again in a moment.")
		return web.RedirectRoute("plans")
	case err != nil:
		return web.Fail(err)
	}

	return inertia.Location(link)
}
```

- `ItemPriceIDs` is the plan's item price, then any addons and charges, one of each unless `Quantities` says otherwise:
  `Quantities: map[string]int32{"team-usd-monthly": 5}` sells 5 seats. Each must be at least 1, and for an item price in
  `ItemPriceIDs`. Chargebee refuses more than 1 of a flat fee.
- `cashier.CheckoutURL(ctx, &user, returnURL, "basic-usd-monthly")` is shorter without a trial, a coupon, or quantities.
- Without `TrialEnd`, the plan's own trial applies.
- Chargebee refuses two coupons of the same type, with an error that isn't `ErrInvalidCoupon`.
- To show a discount before the checkout, use the SDK's `Estimate.CreateSubItemEstimate` for each plan. Its variant for a
  customer can't run in parallel.

## Subscriptions

`cashier.Subscriptions(ctx, user)` returns them newest first. `cashier.FindSubscription(ctx, user, id)` returns one of
them, or `ErrSubscriptionNotFound` if it's missing or someone else's. Use their methods rather than comparing statuses and
dates. They make no calls:

| Method | True when it's |
| --- | --- |
| `Valid()` | Active, in a trial, or cancelled with time left. Use it to decide access. |
| `OnTrial()`, `HasExpiredTrial()` | In its trial, even if it's set to cancel, or past one that it had |
| `Recurring()` | Valid, past any trial, and going to renew |
| `Cancelled()` | Cancelled, whether or not it's over |
| `OnGracePeriod()`, `Ended()` | Cancelled with time left, or cancelled and over |
| `Paused()` | Paused, which isn't valid |

- `cashier.Subscribed(ctx, user)` is whether any is valid. A user with unpaid invoices can still be.
- `cashier.SubscribedToPrice(ctx, user, "pro-usd-monthly", "pro-usd-yearly")` is whether any valid one is to those plans.

| Field | Meaning |
| --- | --- |
| `ChargebeeStatus` | `active`, `in_trial`, `non_renewing` (set to cancel), `paused`, `cancelled`, or `future` |
| `ChargebeePrice`, `Quantity` | The plan's item price ID and quantity. Addons and charges are in its items. |
| `TrialEndsAt` | When the trial ends or ended, or nil |
| `EndsAt` | When it ends or ended, or nil if it renews |

Its plan, addons, and charges are in the `subscription_items` table, from the database:

- `subscription.Items(ctx)` returns `[]cashier.SubscriptionItem`, each with `ChargebeePrice`, `ItemType`
  (`chargebee.ItemTypePlan`, `ItemTypeAddon`, or `ItemTypeCharge`), and `Quantity`.
- `subscription.FindItem(ctx, "support-usd-monthly")` returns one, or `cashier.ErrSubscriptionItemNotFound`.
- `subscription.HasPrice(ctx, "support-usd-monthly")` is whether it has any of the item prices. It doesn't check `Valid()`,
  so check both before giving access to an addon. `SubscribedToPrice` only looks at plans.
- A charge billed straight away isn't stored, because Chargebee doesn't keep it on the subscription.

| Call | What it does |
| --- | --- |
| `subscription.Cancel(ctx)` | Cancels at the end of the term or trial. The user keeps access until then. |
| `subscription.RemoveScheduledCancellation(ctx)` | Undoes that before it ends |
| `subscription.CancelAt(ctx, at)` | Cancels at a future time. It renews until then. No credit. |
| `subscription.CancelNow(ctx)` | Ends it now, for good. No credit, and unpaid invoices stay due. |
| `subscription.Swap(ctx, plan, cashier.Prorate)` | Switches plan now, and may charge now. Keeps addons. Removes charges and undoes a scheduled cancellation. |
| `subscription.UpdateQuantity(ctx, 5, cashier.Prorate)` | Changes seats now. Keeps addons, the trial, and a scheduled cancellation. |
| `subscription.AddPrice(ctx, addon, 1, cashier.Prorate)` | Adds an addon now. `cashier.ErrDuplicatePrice` if it has it. |
| `subscription.UpdateItemQuantity(ctx, addon, 3, cashier.Prorate)` | Changes an addon's quantity now. The plan's too. |
| `subscription.RemovePrice(ctx, addon, cashier.Prorate)` | Removes an addon, or a charge not billed yet. Never the plan. |
| `subscription.ExtendTrial(ctx, until)` | Moves the trial's end, later or sooner |
| `subscription.EndTrial(ctx)` | Ends the trial and invoices the customer now |

- These are methods on `*cashier.Subscription`. They update both the subscription and its row, without waiting for the webhook.
- `CancelNow` takes options. `cashier.CreditUnusedTime` gives credit in Chargebee, which isn't a card refund.
  `cashier.InvoiceUnbilledCharges` bills what's pending. Otherwise, the site's settings decide whether that's deleted.
- `Swap` keeps the trial, the addons, and the quantity unless the new plan has a flat fee. Chargebee refuses a plan from
  another product family, or one that an addon doesn't suit: call `RemovePrice` first. It removes charges, even a setup fee
  waiting for the trial to end, so warn the user. A monthly addon on a yearly plan is billed for the year.
- `AddPrice` takes only addons, with a quantity of 1 for a flat fee. `UpdateItemQuantity` and `RemovePrice` return
  `cashier.ErrSubscriptionItemNotFound` for an item that the subscription doesn't have.
- `RemovePrice` sends every other item back to Chargebee, because Chargebee can only remove an item that way. It refuses,
  without changing anything, if another item is billed for a limited number of terms, or is a charge without an event.
  Then remove the item in Chargebee.
- **Choose proration in `Swap`, `UpdateQuantity`, and the addon methods.** `cashier.Prorate` charges for the rest of the term now,
  less credit for what's unused. With `cashier.NoProrate`, more seats, or a dearer plan with the same billing period, are free
  until the renewal, and a plan with another period is charged in full. Without either, the site's setting decides.
- Chargebee refuses any quantity for a flat-fee plan.
- `ExtendTrial` and `EndTrial` return an error unless the subscription is `OnTrial()` and not `Cancelled()`. Call
  `RemoveScheduledCancellation` first if it's set to cancel.
- Ask users to confirm each of these, and say what it costs.

```go
// Cancel cancels one of the user's subscriptions at the end of its term.
func Cancel(r *web.Request) *web.Response {
	id, err := r.PathInt("subscription")
	if err != nil {
		return web.Fail(err)
	}
	subscription, err := cashier.FindSubscription(r, models.CurrentUser(r), id)
	if err != nil {
		return web.Fail(err) // A 404 if it isn't theirs.
	}
	if !subscription.Cancelled() {
		if err := subscription.Cancel(r); err != nil {
			return web.Fail(err)
		}
	}

	return web.RedirectRoute("dashboard")
}
```

## Invoices, payments, and the portal

| Call | Notes |
| --- | --- |
| `Invoices(ctx, &user)` | The latest 24, as `*chargebee.Invoice`. Check `Status`: they may be unpaid or voided. |
| `subscription.UpcomingInvoice(ctx)` | The next invoice's `Date` and `AmountDue`, or nil if there won't be one. Find it with `FindSubscription`. |
| `InvoicePDFURL(ctx, &user, id)` | Checks that it's the user's, and returns `ErrInvoiceNotFound` if not |
| `PaymentURL(ctx, &user, returnURL)` | Where the user pays everything they owe |
| `BillingPortalURL(ctx, &user, returnURL)` | Where they manage cards and billing. The link works once, within an hour. |
| `InvoicePrice(ctx, &user, "setup-fee-usd", 1)` | Charges once, outside any subscription. Only charge item prices. |
| `cashier.Tab{...}.Invoice(ctx, &user)` | Several charge item prices, `Quantities`, custom `Charges` with `CurrencyCode`, `CouponIDs`, `IdempotencyKey` |

- `PaymentURL` accepts a return URL only on port 80, 443, 8080, or 8443. For `http://localhost:8000`, pass `""` and open the
  link in a new tab. The checkout and the portal take any port.
- A single charge returns the `*chargebee.Invoice`, which may be unpaid: check `Status`. A declined card gives
  `payment_due` and no error. No card with automatic collection on gives `cashier.ErrNoPaymentMethod`. Give a `Tab` an
  `IdempotencyKey`, such as the order's ID, so a retry doesn't charge twice. No webhook saves anything for it.
- The portal fails with `portal_access_disabled_for_api` until **Allow access to customer portal via API** is on, in the
  Chargebee site's portal settings.

## Webhooks

The package adds `POST /chargebee/webhook`, with basic auth, and handles customers being changed or deleted, and
subscriptions being created, changed, renewed, paused, or cancelled. Don't write your own route.

- **In development:** run `laravel cashier:listen-webhook` beside the app. It needs the Chargebee CLI, from
  `npm install -g @chargebee/cli`, version 1.5.7 or later. It forwards to the webhook on `APP_URL`, or on
  `http://localhost:8000`.
- **In production:** add the webhook in Chargebee, with the same username and password, and API version V2.
- **"Ready!", but no events:** `CHARGEBEE_REGION` is wrong. **`401`:** restart the app after changing `.env`.

For other events, add a listener for `cashier.WebhookReceived`. An event may arrive late, out of order, or twice. If the
listener returns an error, Chargebee sends it again.

```go
func HandleChargebee(ctx context.Context, e cashier.WebhookReceived) error {
	if e.Type != chargebee.EventTypePaymentFailed {
		return nil
	}
	var failed webhook.PaymentFailedEvent // github.com/chargebee/chargebee-go/v4/webhook

	return json.Unmarshal(e.Payload, &failed)
}
```

## Other Chargebee calls

Use the SDK's client, and pass on the context:

```go
func retrieveCoupon(ctx context.Context, id string) (*chargebee.Coupon, error) {
	request := &chargebee.CouponRetrieveRequest{Id: id}
	request.SetContext(ctx)
	response, err := cashier.From(ctx).Client().Coupon.Retrieve(request)
	if err != nil {
		return nil, err // A *chargebee.Error, with APIErrorCode and Param.
	}

	return response.Coupon, nil
}
```

Chargebee's API docs are Markdown if you add `.md` to a page's URL, such as
`https://apidocs.chargebee.com/docs/api/subscriptions/cancel-subscription-for-items.md`.

## Testing

Never call a real site from tests. Use `cashiertest`'s fake Chargebee, and load the `cashier-chargebee-go-testing` skill for
how:

```go
client := tests.New(t)
fake := cashiertest.New(t, client)
fake.Answer("POST /api/v2/subscriptions/{id}/cancel_for_items", `{"subscription":{"id":"sub_1","status":"non_renewing"}}`)
```

- Create users with `ChargebeeID: new("cb_ada")` when the test doesn't need a new customer.
- Insert subscriptions with `model.Create(ctx, &cashier.Subscription{UserID: user.ID, ...})`.
- Set `CustomFields: &chargebee.CustomFields{}` on a `chargebee.Customer` that you build yourself, or `Get` panics.

## From Cashier for PHP

| PHP | Go |
| --- | --- |
| `createAsChargebeeCustomer()` | `cashier.CreateAsCustomer`, but new users get one automatically |
| `syncChargebeeCustomerDetails()` | `cashier.SyncCustomer` |
| `newSubscription(...)->checkout()` | `cashier.CheckoutURL` or `cashier.Checkout` |
| `trialDays()`, `withCoupons()` | `Checkout.TrialEnd`, `Checkout.CouponIDs` |
| `subscribed()`, `subscriptions` | `cashier.Subscribed`, `cashier.Subscriptions` |
| `subscribedToPrice()`, `onPrice()` | `cashier.SubscribedToPrice` |
| `subscribedToProduct()` | Not stored. Pass all the product's item prices to `cashier.SubscribedToPrice`. |
| `canceled()`, `onTrial()`, `onGracePeriod()` | The same methods on `cashier.Subscription`, but `Cancelled()` has two Ls |
| `cancel()`, `cancelAt()`, `cancelNow()` | `subscription.Cancel`, `subscription.CancelAt`, `subscription.CancelNow` |
| `updateQuantity()`, `incrementQuantity()` | `subscription.UpdateQuantity`, with the new total, such as `subscription.Quantity+1` |
| `extendTrial()`, `endTrial()` | `subscription.ExtendTrial`, `subscription.EndTrial` |
| `resume()` | It un-pauses in PHP. To undo a cancellation, use `subscription.RemoveScheduledCancellation`. |
| `swap()`, `prorate()`, `noProrate()` | `subscription.Swap`, with `cashier.Prorate` or `cashier.NoProrate`. It keeps addons. |
| `addPrice()`, `removePrice()` | `subscription.AddPrice`, `subscription.RemovePrice` |
| `updateQuantity($qty, $price)` | `subscription.UpdateItemQuantity` |
| `invoices()`, `upcomingInvoice()`, `downloadInvoice()` | `cashier.Invoices`, `subscription.UpcomingInvoice`, `cashier.InvoicePDFURL` |
| `billingPortalUrl()` | `cashier.BillingPortalURL` |
| `invoicePrice()` | `cashier.InvoicePrice` |
| `newInvoice()->tabPrice()->tabFor()->invoice()` | `cashier.Tab{ItemPriceIDs, Quantities, Charges}.Invoice` |

**Not in the package:** creating subscriptions without the checkout, pausing, coupons on existing subscriptions, managing saved cards, payment intents (`pay`, `findPayment`), refunds,
usage-based billing, feature access, credit balances, tax options, and guest checkout. Say so, and use the SDK's client
rather than inventing a method. The webhook updates the `subscriptions` table afterwards.
