# Cashier for Chargebee (Laravel for Go)

- [Requirements](#requirements)
- [Installation](#installation)
- [Configuration](#configuration)
  - [Chargebee API](#chargebee-api)
  - [Billable Model](#billable-model)
  - [Using Another Table](#using-another-table)
  - [Environment Variables](#environment-variables)
- [Customers](#customers)
  - [Creating Customers](#creating-customers)
  - [Creating Customers for Existing Users](#creating-customers-for-existing-users)
  - [Updating Customers](#updating-customers)
  - [Adding Your Own Fields](#adding-your-own-fields)
  - [Billing Portal](#billing-portal)
- [Handling Chargebee Webhooks](#handling-chargebee-webhooks)
  - [Route and Basic Authentication](#route-and-basic-authentication)
  - [Webhooks in Development](#webhooks-in-development)
  - [Configuring Webhooks in Chargebee](#configuring-webhooks-in-chargebee)
  - [Changes Made in Chargebee](#changes-made-in-chargebee)
  - [Handling Other Events](#handling-other-events)
- [Checkout](#checkout)
  - [Subscription Checkouts](#subscription-checkouts)
  - [Checkouts With Quantities](#checkouts-with-quantities)
  - [Checkouts With a Trial](#checkouts-with-a-trial)
  - [Applying Coupons](#applying-coupons)
- [Subscriptions](#subscriptions)
  - [Retrieving Subscriptions](#retrieving-subscriptions)
  - [Finding a User's Subscription](#finding-a-users-subscription)
  - [Checking Subscription Status](#checking-subscription-status)
  - [Subscription Items](#subscription-items)
  - [Cancelling Subscriptions](#cancelling-subscriptions)
  - [Resuming Subscriptions](#resuming-subscriptions)
  - [Cancelling Immediately](#cancelling-immediately)
  - [Changing Plans](#changing-plans)
  - [Subscription Quantity](#subscription-quantity)
  - [Adding and Removing Addons](#adding-and-removing-addons)
- [Subscription Trials](#subscription-trials)
- [Single Charges](#single-charges)
  - [Charging a Price](#charging-a-price)
  - [Charging Several Things at Once](#charging-several-things-at-once)
  - [Paid and Unpaid Charges](#paid-and-unpaid-charges)
- [Invoices](#invoices)
  - [Retrieving Invoices](#retrieving-invoices)
  - [Upcoming Invoices](#upcoming-invoices)
  - [Generating Invoice PDFs](#generating-invoice-pdfs)
  - [Paying Invoices](#paying-invoices)
- [Other Chargebee Calls](#other-chargebee-calls)
- [Testing](#testing)
- [AI Coding Agents](#ai-coding-agents)

<a name="requirements"></a>

## Requirements

- Go 1.27 or later
- [Laravel for Go](https://laravel.com/go) (`go.laravel.com`) v0.3.0. Laravel for Go is in beta.
- A Chargebee site on Product Catalog 2.0

<a name="installation"></a>

## Installation

First, add the package to your application:

```shell
go get github.com/chargebee/cashier-chargebee-go
```

Then install it in `bootstrap/app.go`:

```go
Packages: []laravel.Package{cashier.New[models.User]()},
```

Then migrate your database:

```shell
laravel migrate
```

The migrations add a `chargebee_id` column to your `users` table, and create a `subscriptions` table for your users'
subscriptions.

<a name="configuration"></a>

## Configuration

<a name="chargebee-api"></a>

### Chargebee API

Set your site and API key in your application's `.env` file. The application doesn't start without them:

```ini
CHARGEBEE_SITE=acme-test
CHARGEBEE_API_KEY=test_...
```

- `CHARGEBEE_SITE` is your site's name, the `acme-test` in `https://acme-test.chargebee.com`.
- `CHARGEBEE_API_KEY` authenticates the package's requests. Learn how to create one in the
  [Chargebee documentation](https://www.chargebee.com/docs/api_keys.html).

<a name="billable-model"></a>

### Billable Model

Embed `cashier.Billable` in your user model, and describe the Chargebee customer that each user should have:

```go
type User struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	cashier.Billable
}

func (u *User) ChargebeeCustomer() *chargebee.CustomerCreateRequest {
	return &chargebee.CustomerCreateRequest{FirstName: u.Name, Email: u.Email}
}
```

`chargebee` is `github.com/chargebee/chargebee-go/v4`. The model needs an `int64` ID.

<a name="using-another-table"></a>

### Using Another Table

If your billable model isn't in `users`, set its table:

```go
cashier.New[models.Team](func(cfg *cashier.Config) { cfg.Table = "teams" })
```

> [!WARNING]
> Set the table before you first run `laravel migrate`, because the migration adds `chargebee_id` to the table set at that
> time. If you change it later, the new table gets the column, but the old one keeps its column and its customers' IDs. The
> `subscriptions` table's column is still called `user_id`, whatever the table is.

<a name="environment-variables"></a>

### Environment Variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `CHARGEBEE_SITE` | | Your site's name |
| `CHARGEBEE_API_KEY` | | Your site's API key |
| `CHARGEBEE_DOMAIN` | `chargebee.com` | Another API domain, such as a fake server's |
| `CHARGEBEE_PROTOCOL` | `https` | Used only with `CHARGEBEE_DOMAIN` |
| `CHARGEBEE_REGION` | | Your site's region, for `cashier:listen-webhook`: `us`, `eu`, or `au` |
| `CASHIER_WEBHOOK_USERNAME` | | The webhook's basic auth username |
| `CASHIER_WEBHOOK_PASSWORD` | | The webhook's basic auth password |
| `CASHIER_PATH` | `chargebee` | The prefix of the webhook's URL |

<a name="customers"></a>

## Customers

<a name="creating-customers"></a>

### Creating Customers

Cashier creates a customer in Chargebee for each new user. `model.Create` dispatches `model.Created[models.User]`, and the
package queues a `cashier.CreateCustomer` job for it. The job creates the customer and stores its ID in `chargebee_id`.

- A queue worker must be running (`laravel dev` starts one).
- The job gets 5 tries, with one idempotency key across them, so a retry doesn't create a second customer.
- Users rolled back with their transaction, or created with a `ChargebeeID`, are skipped.
- Writes that don't dispatch model events, such as `db.Table` inserts and seeders with `WithoutEvents`, are skipped.

When a customer is deleted in Chargebee, the [`customer_deleted` webhook](#handling-chargebee-webhooks) clears the
`chargebee_id` of their user. The user stays.

<a name="creating-customers-for-existing-users"></a>

### Creating Customers for Existing Users

For users that existed before you installed the package, create their customer yourself:

```go
customer, err := cashier.CreateAsCustomer(ctx, &user)
```

It returns `cashier.ErrCustomerAlreadyCreated` if the user already has a `chargebee_id`.

<a name="updating-customers"></a>

### Updating Customers

After a user's details change, send them to Chargebee:

```go
if err := model.Update(ctx, &user, db.Values{"name": name, "email": email}); err != nil {
	return err
}
customer, err := cashier.SyncCustomer(ctx, &user)
```

It sends what `ChargebeeCustomer` returns, and [custom fields](#adding-your-own-fields). Nothing syncs automatically.

- Empty fields keep their value in Chargebee, except that a user with only a first or last name clears the other one.
- It returns `cashier.ErrCustomerNotFound` if the user has no `chargebee_id`, or their customer was deleted.

> [!NOTE]
> Billing addresses and VAT numbers aren't synced, even if `ChargebeeCustomer` returns them. To update them, use the SDK's
> `Customer.UpdateBillingInfo` through [the client](#other-chargebee-calls).

To take changes the other way, from Chargebee to your users, see [Changes Made in Chargebee](#changes-made-in-chargebee).

<a name="adding-your-own-fields"></a>

### Adding Your Own Fields

Your `users` table can have any columns you like. The package uses only `id` and `chargebee_id`, and sends only what your
model's methods return. This example adds three columns: one that Chargebee has a field for, one that you made a custom
field for, and one that stays in your application.

1. Run `laravel make:migration add_profile_to_users_table`, add the columns, and run `laravel migrate`:

   ```go
   return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
   	table.String("phone").Default("")
   	table.String("tier").Default("")
   	table.String("theme").Default("")
   })
   ```

2. Add them to the model, and return the ones for Chargebee:

   ```go
   type User struct {
   	// ...
   	Phone string `json:"phone"`
   	Tier  string `json:"tier"`
   	Theme string `json:"theme"` // Only in your table.
   }

   func (u *User) ChargebeeCustomer() *chargebee.CustomerCreateRequest {
   	return &chargebee.CustomerCreateRequest{FirstName: u.Name, Email: u.Email, Phone: u.Phone}
   }

   var _ cashier.CustomFielder = (*User)(nil)

   func (u *User) ChargebeeCustomFields() map[string]string {
   	return map[string]string{"cf_tier": u.Tier}
   }
   ```

3. To also take changes made in Chargebee, return them from [`FromChargebeeCustomer`](#changes-made-in-chargebee):

   ```go
   values["phone"] = customer.Phone
   values["tier"] = customer.CustomFields.Get("cf_tier")
   ```

Both methods are used when the customer is created and by `SyncCustomer`.

| Where the data goes | How |
| --- | --- |
| A field that Chargebee has | Return it from `ChargebeeCustomer` |
| A custom field | Create it in Chargebee for customers, then return it from `ChargebeeCustomFields`. An empty value clears it. |
| Chargebee, without creating a field | Put it in `MetaData` in `ChargebeeCustomer`. Each sync replaces all of the customer's metadata. |
| Only your table | Nothing to do |

- Check the spelling of custom fields. Chargebee ignores a name that it doesn't know, without an error.
- If you already have users, their new column is empty, and syncing it would clear what Chargebee has. Make the column
  nullable, and leave the custom field out of the map while it's `nil`.
- In tests, set `CustomFields: &chargebee.CustomFields{}` on a `chargebee.Customer` that you make yourself. Without it, the
  SDK panics when you read one. Customers from Chargebee always have it.

<a name="billing-portal"></a>

### Billing Portal

Users can manage their payment methods, invoices, and subscriptions in Chargebee's self-serve portal.

First, let the API open the portal. It's a setting of each Chargebee site, so do this for your test and live sites:

1. In Chargebee, go to **Settings > Configure Chargebee > Customer Facing Essentials > Checkout and Self Serve Portal >
   Portal**.
2. Turn on **Allow access to customer portal via API**, and save.

Then create a link, and redirect the user to it:

```go
link, err := cashier.BillingPortalURL(ctx, &user, "https://your-app.com/dashboard")
```

Users return to the URL you pass when they log out of the portal. The link logs them in, works once, and expires after an
hour, so create one for each visit and don't store it.

| Error | Cause |
| --- | --- |
| `Customer portal access via API is disabled` (`portal_access_disabled_for_api`) | The setting above is off for the site in `CHARGEBEE_SITE`. |
| `cashier.ErrCustomerNotFound` | The user has no `chargebee_id`, or their customer was deleted. |

<a name="handling-chargebee-webhooks"></a>

## Handling Chargebee Webhooks

Chargebee tells your application about changes with webhooks. Cashier uses them to:

- Save users' [subscriptions](#subscriptions), and update them when they change, renew, pause, or are cancelled.
- Clear a user's `chargebee_id` when their customer is deleted (`customer_deleted`), as Cashier for PHP does.
- [Update the user](#changes-made-in-chargebee) when their customer changes (`customer_changed`).

<a name="route-and-basic-authentication"></a>

### Route and Basic Authentication

The package adds the route, `POST /chargebee/webhook`. Choose a username and password, and set them in `.env`. Every webhook
gets a `401` until you do:

```ini
CASHIER_WEBHOOK_USERNAME=chargebee
CASHIER_WEBHOOK_PASSWORD=a-long-random-password
```

To change the route's prefix, set `CASHIER_PATH`.

<a name="webhooks-in-development"></a>

### Webhooks in Development

Chargebee can't reach `localhost`, so the [Chargebee CLI](https://www.chargebee.com/docs/cli/listen) forwards your test
site's events to you. Install version 1.5.7 or later, with `npm install -g @chargebee/cli`, and set your site's region in
`.env`: `us`, `eu`, or `au`.

```ini
CHARGEBEE_REGION=us
```

With your application running, start forwarding in another terminal:

```shell
laravel cashier:listen-webhook
```

This runs `chargebee listen --forward-to http://localhost:8000/chargebee/webhook` for the site in `.env`, and sends the
webhook's username and password with each event. The address comes from `APP_URL` in `.env`, or
is `http://localhost:8000` if that isn't set. You don't need a webhook in Chargebee.

| Flag | Purpose |
| --- | --- |
| `--forward-to` | Another URL to forward to, instead of the webhook on `APP_URL` |
| `--events` | Forward only these events, such as `customer_deleted,payment_failed` |

| Problem | Cause |
| --- | --- |
| "Ready!", but no events arrive | `CHARGEBEE_REGION` is wrong. The CLI doesn't report it. |
| `→ failed: Unable to forward` | `APP_URL` isn't where the application runs. Match its port to `SERVER_PORT`. |
| `→ 401` | The CLI is older than 1.5.7, so it sends no login, or the application started before you changed `.env`. |

<a name="configuring-webhooks-in-chargebee"></a>

### Configuring Webhooks in Chargebee

In production, go to **Settings > Configure Chargebee > API Keys and Webhooks > Webhooks** in Chargebee, and add a webhook:

- **URL:** `https://your-app.com/chargebee/webhook`
- **Basic authentication:** the same username and password
- **API version:** V2
- **Events:** `customer_deleted`, `customer_changed`, the `subscription_` events for being created, started, activated,
  changed, renewed, paused, resumed, cancelled, reactivated, and deleted, for a cancellation being scheduled or removed, and
  for a trial being extended, and any others that you handle. Include the "with backdating" ones if you backdate

<a name="changes-made-in-chargebee"></a>

### Changes Made in Chargebee

To update users when their customer changes in Chargebee, add a method to your model that returns the columns to update.
Without it, those changes are ignored:

```go
var _ cashier.CustomerReceiver = (*User)(nil)

func (u *User) FromChargebeeCustomer(customer *chargebee.Customer) db.Values {
	values := db.Values{"name": customer.FirstName}
	if customer.Email != "" {
		values["email"] = strings.ToLower(customer.Email)
	}
	return values
}
```

- If users log in with their email, anyone who can edit customers in Chargebee can change that login. Leave `email` out
  to prevent it.
- The package retrieves the customer from Chargebee for each event, because events may arrive late or out of order.
- If another user already has the email, and the column is unique, nothing is updated and a warning is logged.

<a name="handling-other-events"></a>

### Handling Other Events

The package dispatches `cashier.WebhookReceived` for every webhook, after handling it. Listen for it in
`listeners/listeners.go` to handle other events, or to do more when a customer is deleted:

```go
func HandleChargebee(ctx context.Context, e cashier.WebhookReceived) error {
	if e.Type != chargebee.EventTypePaymentFailed {
		return nil
	}
	var failed webhook.PaymentFailedEvent
	if err := json.Unmarshal(e.Payload, &failed); err != nil {
		return err
	}
	// ...
	return nil
}
```

If a listener returns an error, the webhook answers `500` and Chargebee sends it again.

<a name="checkout"></a>

## Checkout

Cashier sells subscriptions through Chargebee's hosted checkout, so your application never handles card details.

<a name="subscription-checkouts"></a>

### Subscription Checkouts

Create a link to the checkout, and redirect the user to it:

```go
link, err := cashier.CheckoutURL(ctx, &user, "https://your-app.com/dashboard", "basic-usd-monthly")
```

The last argument is the plan's **item price ID** in Chargebee. Add more to sell addons and charges with the plan, one of
each. For more than one, see [Checkouts With Quantities](#checkouts-with-quantities).

```go
link, err := cashier.CheckoutURL(ctx, &user, returnURL, "basic-usd-monthly", "support-usd-monthly", "setup-fee-usd")
```

Chargebee sends users to the URL you pass when they finish or cancel.

> [!WARNING]
> Checkout needs [webhooks](#handling-chargebee-webhooks). The subscription is saved in your database only when the
> `subscription_created` webhook arrives, often a few seconds after the user returns. Without it, the user pays, but
> `cashier.Subscribed` stays false. In development, run [`laravel cashier:listen-webhook`](#webhooks-in-development). In
> production, [add the webhook in Chargebee](#configuring-webhooks-in-chargebee). Don't rely on the visit to your URL, which
> anyone can make.

- Each checkout starts another subscription, even if the user has one. Check
  [`cashier.Subscribed`](#checking-subscription-status) first. It can't see a checkout that's open but not paid, so a user
  with two open can still pay for both.
- It returns `cashier.ErrCustomerNotFound` if the user has no `chargebee_id`. If Chargebee answers `resource_not_found`,
  an item price ID is wrong.

<a name="checkouts-with-quantities"></a>

### Checkouts With Quantities

To sell more than one of an item price, such as 5 seats of a plan or 3 of an addon for extra storage, describe the checkout
and give their quantities:

```go
link, err := cashier.Checkout{
	ItemPriceIDs: []string{"team-usd-monthly", "support-usd-monthly", "storage-usd-monthly"},
	Quantities:   map[string]int32{"team-usd-monthly": 5, "storage-usd-monthly": 3},
	ReturnURL:    "https://your-app.com/dashboard",
}.URL(ctx, &user)
```

Item prices without a quantity, such as `support-usd-monthly` here, get 1. The subscription's quantities are
[saved](#subscription-items) when the webhook arrives: the plan's as the subscription's `Quantity`, and every item's in its
items.

- **Refused before calling Chargebee:** a quantity below 1, and one for an item price that isn't in `ItemPriceIDs`.
- **Refused by Chargebee:** more than 1 of an item price with a flat fee (`This param should not be sent for on_off addon
  type`), and an addon whose billing period doesn't suit the plan's, such as a monthly addon with a weekly plan (`terms are
  incompatible`).

<a name="checkouts-with-a-trial"></a>

### Checkouts With a Trial

To start the subscription with a free trial, describe the checkout and set when the trial ends:

```go
link, err := cashier.Checkout{
	ItemPriceIDs: []string{"basic-usd-monthly"},
	ReturnURL:    "https://your-app.com/dashboard",
	TrialEnd:     time.Now().AddDate(0, 0, 14),
}.URL(ctx, &user)
```

Users are first charged when the trial ends, and count as [subscribed](#checking-subscription-status) during it. Nothing
stops a user from taking a second trial, so offer one only to users who have had no subscriptions. Without `TrialEnd`, the
plan's own trial in Chargebee applies.

<a name="applying-coupons"></a>

### Applying Coupons

To apply a coupon, add its ID in Chargebee. It works with or without a trial:

```go
link, err := cashier.Checkout{
	ItemPriceIDs: []string{"basic-usd-monthly"},
	ReturnURL:    "https://your-app.com/dashboard",
	CouponIDs:    []string{"WELCOME10"},
}.URL(ctx, &user)
if errors.Is(err, cashier.ErrInvalidCoupon) {
	// Tell the user that the code doesn't work.
}
```

It returns `cashier.ErrInvalidCoupon` if a coupon doesn't exist, has expired or been used up, or isn't for that plan. Two
coupons of the same type, such as two that take a percentage off the invoice, are refused with another error.

<a name="subscriptions"></a>

## Subscriptions

[Webhooks](#handling-chargebee-webhooks) save users' subscriptions in the `subscriptions` table, and update them when they
change, renew, pause, or are cancelled in Chargebee.

- A subscription that's deleted in Chargebee, on its own or with its customer, stays here as `cancelled`.
- One that's set to cancel at the end of its term is `non_renewing` until then, and `EndsAt` is when it ends.
- Its plan, addons, and charges are saved as [items](#subscription-items).
- A subscription from before you set up the webhook is saved the next time that it changes or renews.

<a name="retrieving-subscriptions"></a>

### Retrieving Subscriptions

To read a user's subscriptions, newest first:

```go
subscriptions, err := cashier.Subscriptions(ctx, &user)
```

Each has its Chargebee ID and status, the plan's item price ID and quantity, and when its trial and the subscription end.

> [!WARNING]
> A user can have several subscriptions, including ones that have ended, because each checkout starts another. The first
> one isn't always the one that's in use. To decide what a user can access, use
> [`cashier.Subscribed`](#checking-subscription-status), or check each subscription's `Valid`.

<a name="finding-a-users-subscription"></a>

### Finding a User's Subscription

To find the one that a request names, such as by an ID in its URL, use `FindSubscription`. It only finds the user's own, so
nobody can change someone else's by changing the ID:

```go
subscription, err := cashier.FindSubscription(r, user, id)
if err != nil {
	return web.Fail(err) // A 404 if it isn't theirs.
}
```

It returns `ErrSubscriptionNotFound` if the subscription doesn't exist or is someone else's.

> [!WARNING]
> A subscription's methods, below, don't check whose subscription it is. Always find it with `FindSubscription`.

<a name="checking-subscription-status"></a>

### Checking Subscription Status

To check whether a user is subscribed:

```go
subscribed, err := cashier.Subscribed(ctx, &user)
```

It's true if any of their subscriptions is active, in a trial, or cancelled with time left in its term. Paused ones don't
count. To check that it's to certain plans, pass their item price IDs:

```go
pro, err := cashier.SubscribedToPrice(ctx, &user, "pro-usd-monthly", "pro-usd-yearly")
```

To check a single subscription, call its methods:

| Method | True when it's |
| --- | --- |
| `Valid` | Active, in a trial, or cancelled with time left |
| `OnTrial` | In its trial, even if it's set to cancel |
| `HasExpiredTrial` | Past a trial that it had |
| `Recurring` | Valid, past any trial, and going to renew |
| `Cancelled` | Cancelled, whether or not it's over |
| `OnGracePeriod` | Cancelled, with time left. It can still be kept. |
| `Ended` | Cancelled and over |
| `Paused` | Paused |

<a name="subscription-items"></a>

### Subscription Items

Each subscription's plan, addons, and charges are stored in the `subscription_items` table, which `laravel migrate` creates.
To read them, oldest first:

```go
items, err := subscription.Items(ctx)
for _, item := range items {
	fmt.Println(item.ChargebeePrice, item.ItemType, item.Quantity) // support-usd-monthly addon 3
}
```

`ItemType` is `chargebee.ItemTypePlan`, `ItemTypeAddon`, or `ItemTypeCharge`. The plan is also on the subscription itself,
as `ChargebeePrice` and `Quantity`.

To find one item by its item price ID:

```go
item, err := subscription.FindItem(ctx, "support-usd-monthly")
if errors.Is(err, cashier.ErrSubscriptionItemNotFound) {
	// The subscription doesn't have it.
}
```

To check whether a subscription has an addon, or any of several item prices:

```go
support, err := subscription.HasPrice(ctx, "support-usd-monthly", "support-usd-yearly")
```

`HasPrice` doesn't check that the subscription is [valid](#checking-subscription-status), so check `Valid` as well before
giving access. `cashier.SubscribedToPrice` only looks at plans. To change a subscription's addons, see
[Adding and Removing Addons](#adding-and-removing-addons).

- Items are saved by the same [webhooks](#handling-chargebee-webhooks) as their subscription, and by `Swap` and the other
  methods that change it. An item that Chargebee removes is deleted.
- A charge that's billed straight away isn't kept on the subscription in Chargebee, so it
  isn't saved. One that waits for an event, such as a setup fee charged when a trial ends, is, and it stays after it's
  charged.
- A subscription saved before you updated the package gets its plan when you migrate, and its addons and charges with its
  next webhook.

<a name="cancelling-subscriptions"></a>

### Cancelling Subscriptions

To cancel a subscription at the end of its term, or of its trial:

```go
err := subscription.Cancel(ctx)
```

The user stays subscribed until then, and `EndsAt` is when it ends.

To cancel it at another time in the future instead:

```go
err := subscription.CancelAt(ctx, time.Now().AddDate(0, 2, 0))
```

Until then, it renews as usual. If it ends partway through a term, the user gets no credit for the rest.

<a name="resuming-subscriptions"></a>

### Resuming Subscriptions

To undo a scheduled cancellation before the subscription ends:

```go
err := subscription.RemoveScheduledCancellation(ctx)
```

<a name="cancelling-immediately"></a>

### Cancelling Immediately

To end a subscription straight away, even one in a trial or already set to cancel:

```go
err := subscription.CancelNow(ctx)
```

This can't be undone. The user gets no refund or credit for the rest of the term, and still owes any unpaid invoice. To
change that, pass one or both of these:

```go
err := subscription.CancelNow(ctx, cashier.CreditUnusedTime, cashier.InvoiceUnbilledCharges)
```

- **`CreditUnusedTime`** gives credit for the rest of the term. It lowers what the user owes on an unpaid invoice. If they've
  paid, it becomes refundable credit in Chargebee, not money back on their card. Refund it there if you want to.
- **`InvoiceUnbilledCharges`** invoices charges that Chargebee hasn't billed yet. Without it, your site's cancellation
  settings decide whether they're invoiced or deleted.

Subscriptions with a contract term need other options, so cancel those with the SDK's `Subscription.CancelForItems`.

<a name="changing-plans"></a>

### Changing Plans

To move a subscription to another plan now, pass the plan's item price ID:

```go
err := subscription.Swap(ctx, "pro-usd-yearly", cashier.Prorate)
```

- **`Prorate`** charges for the new plan now, less credit for the time left on the old one.
- **`NoProrate`** gives no credit. Moving from monthly to yearly costs the full yearly price now, but moving to a dearer plan
  with the **same billing period is free until the next renewal**. Without either option, your site's proration setting
  decides.
- **Kept:** [addons](#adding-and-removing-addons), with their quantities, the rest of a trial, and the plan's quantity, unless
  the new plan has a flat fee.
- **Not kept:** charges, and a scheduled cancellation, which is undone so the subscription renews.
- **Refused:** plans in another product family, and a plan that one of the subscription's addons doesn't suit.

Only the plan changes, so the subscription's addons move to the new plan. What that costs depends on their billing period:

| Addon | New plan | What Chargebee does |
| --- | --- | --- |
| Monthly | Monthly | Keeps billing it monthly |
| Monthly | Yearly | Bills it with the plan, for the whole year: 12 times its monthly price |
| Any | Another product family | Refuses the swap. Remove the addon first. |

> [!WARNING]
> Swapping removes the subscription's charges, **including one that waits for an event**, such as a setup fee due when the
> trial ends. Chargebee does this on any change of plan. If the fee should still be billed, add it to the subscription again
> in Chargebee. A charge that's already billed is gone either way.

> [!WARNING]
> Swapping keeps addons. If an addon only makes sense with the old plan, [remove it](#adding-and-removing-addons) first:
>
> ```go
> if err := subscription.RemovePrice(ctx, "basic-support-usd-monthly"); err != nil {
> 	return err
> }
> err := subscription.Swap(ctx, "pro-usd-monthly", cashier.Prorate)
> ```
>
> Each call is its own change in Chargebee. If the swap fails, the addon stays removed.

<a name="subscription-quantity"></a>

### Subscription Quantity

To change the number of seats, or any other quantity of the plan:

```go
err := subscription.UpdateQuantity(ctx, 5, cashier.Prorate)
```

- **`Prorate`** charges for more seats now, for the rest of the term, and credits fewer. **`NoProrate`** changes the price only
  at the next renewal. Without either, your site's proration setting decides. If it's off, **more seats are free until the
  next renewal**.
- **Kept:** addons, a trial, and a scheduled cancellation.
- **Refused:** a quantity below 1, and any quantity for a plan with a flat fee.

<a name="adding-and-removing-addons"></a>

### Adding and Removing Addons

To add an addon to a subscription now, pass its item price ID and quantity:

```go
err := subscription.AddPrice(ctx, "support-usd-monthly", 1, cashier.Prorate)
if errors.Is(err, cashier.ErrDuplicatePrice) {
	// It has the addon already. Change its quantity instead.
}
```

To change an addon's quantity, such as extra storage:

```go
err := subscription.UpdateItemQuantity(ctx, "storage-usd-monthly", 5, cashier.Prorate)
```

To remove an addon, or a charge that hasn't been billed yet:

```go
err := subscription.RemovePrice(ctx, "support-usd-monthly", cashier.Prorate)
```

- **`Prorate`** charges for an addon now, for the rest of the term, and credits one that's removed. **`NoProrate`** changes
  the price only at the next renewal. Without either, your site's proration setting decides. If it's off, **an added addon
  is free until the next renewal**.
- **Kept:** the plan, the other items, custom prices, a trial, and a scheduled cancellation.
- **Refused by `AddPrice`:** an addon that the subscription has (`ErrDuplicatePrice`), a quantity other than 1 for an addon
  with a flat fee, and plans and charges. Chargebee refuses an addon that doesn't suit the plan, such as one from another
  product family.
- **Refused by `UpdateItemQuantity`:** an item that the subscription doesn't have (`ErrSubscriptionItemNotFound`), a
  quantity below 1, and charges. For the plan, it's the same as `UpdateQuantity`.
- **Refused by `RemovePrice`:** the plan, which only [cancelling](#cancelling-subscriptions) ends, and an item that the
  subscription doesn't have in Chargebee (`ErrSubscriptionItemNotFound`).

`AddPrice` checks for a duplicate in your database, and `RemovePrice` checks Chargebee. Like the other methods, none of them
check whose subscription it is, so find it with [`FindSubscription`](#finding-a-users-subscription).

> [!WARNING]
> **Chargebee can only remove an item by replacing all of them.** `RemovePrice` retrieves the subscription and sends back
> every other item as it is: its quantity, and a charge's event, so a charge isn't billed twice. Sending back two kinds of
> item could bill them again, so `RemovePrice` refuses, without changing anything, when the subscription has another item
> that's:
>
> - billed for a limited number of terms, or
> - a charge without an event.
>
> Remove the item in Chargebee then. The webhook updates your database.
<a name="subscription-trials"></a>

## Subscription Trials

To start a subscription with a trial, see [Checkouts With a Trial](#checkouts-with-a-trial). To check a trial, use the
subscription's `OnTrial` and `HasExpiredTrial` [methods](#checking-subscription-status).

To move the end of a trial, or to end it and charge the user now:

```go
err := subscription.ExtendTrial(ctx, subscription.TrialEndsAt.AddDate(0, 0, 7))
err := subscription.EndTrial(ctx)
```

> [!WARNING]
> Both return an error if the subscription isn't on a trial, for example because it's already active, or if it's set to
> cancel. Check `OnTrial` and `Cancelled` first. `ExtendTrial` also returns one if the new end isn't in the future.
> `EndTrial` can't be undone: Chargebee invoices the user straight away.

<a name="single-charges"></a>

## Single Charges

<a name="charging-a-price"></a>

### Charging a Price

To charge a user once, outside any subscription, invoice them for a **charge** item price from your Chargebee catalog,
such as a setup fee:

```go
invoice, err := cashier.InvoicePrice(ctx, &user, "setup-fee-usd", 1)
```

Chargebee creates the invoice straight away and charges the user's saved card. The last argument is the quantity.
`InvoicePrice` returns the `*chargebee.Invoice`. Check its `Status`: the charge isn't always paid. See
[Paid and Unpaid Charges](#paid-and-unpaid-charges).

- Only charge item prices can be invoiced. Chargebee refuses plans and addons: `charge item price must be present to create
  invoice`.
- A flat-fee item price takes a quantity of 1, and Chargebee refuses more: `This param should not be sent for on_off addon
  type`.
- It returns `cashier.ErrCustomerNotFound` if the user has no `chargebee_id`.

<a name="charging-several-things-at-once"></a>

### Charging Several Things at Once

To put several charge item prices on one invoice, or amounts that aren't in your catalog, describe a **tab** and invoice
it:

```go
invoice, err := cashier.Tab{
	ItemPriceIDs:   []string{"tshirt-usd", "mug-usd"},
	Quantities:     map[string]int32{"tshirt-usd": 5},
	Charges:        []cashier.Charge{{Amount: 500, Description: "Gift wrapping"}},
	CurrencyCode:   "USD",
	CouponIDs:      []string{"SUMMER21SALE"},
	IdempotencyKey: "order-" + order.ID,
}.Invoice(ctx, &user)
```

- `Quantities` works as at [checkout](#checkouts-with-quantities): item prices without a quantity get 1.
- `Charges` are custom amounts, in the currency's smallest unit, such as cents. Each needs a description, which is the
  invoice line's text. With `Charges`, `CurrencyCode` is required, even when there are item prices too.
- The item prices must all be in the same currency.
- `CouponIDs` apply coupons. If Chargebee refuses one, it returns `cashier.ErrInvalidCoupon` and no invoice is created.

> [!WARNING]
> **Charge once.** Without `IdempotencyKey`, every call creates another invoice, so a double-click or a retried request
> charges the user twice. Pass a key that's the same each time the user asks for the same thing, such as the ID of the
> order in your database. Chargebee then answers a repeated request with the first invoice, and charges nothing more.
> `InvoicePrice` has no key, so use a `Tab` when that matters.

<a name="paid-and-unpaid-charges"></a>

### Paid and Unpaid Charges

What comes back depends on the user's card:

| What happened | Result |
| --- | --- |
| The user's saved card was charged | `invoice.Status` is `chargebee.InvoiceStatusPaid` |
| The user has no saved card, and their automatic collection is off | `chargebee.InvoiceStatusPaymentDue` |
| The card was declined | `chargebee.InvoiceStatusPaymentDue`, and no error |
| The user has no saved card, but their automatic collection is on | `cashier.ErrNoPaymentMethod`, and no invoice |

```go
invoice, err := cashier.InvoicePrice(ctx, &user, "setup-fee-usd", 1)
if errors.Is(err, cashier.ErrNoPaymentMethod) {
	// Send them to the billing portal to add a card.
}
if err == nil && invoice.Status != chargebee.InvoiceStatusPaid {
	// Send them to cashier.PaymentURL to pay it.
}
```

Chargebee retries a declined charge as your site's dunning settings say. The user can also pay it at
[`cashier.PaymentURL`](#paying-invoices). Saving a card turns the customer's automatic collection on.

> [!NOTE]
> A single charge isn't a subscription, so no webhook changes your database. If you record the purchase, do it with the
> returned invoice. To hear when an unpaid one is paid later, listen for `invoice_updated` or `payment_succeeded` with
> [`WebhookReceived`](#handling-other-events).

<a name="invoices"></a>

## Invoices

<a name="retrieving-invoices"></a>

### Retrieving Invoices

To list a user's latest 24 invoices, newest first:

```go
invoices, err := cashier.Invoices(ctx, &user)
```

They come from Chargebee each time, so a slow page can load them after the rest. Each is a `*chargebee.Invoice`, with its
`Id`, `Date`, `Total`, `CurrencyCode`, and `Status`, which is `paid` only once it's paid. Pending invoices are left out,
because their totals can still change.

> [!NOTE]
> Amounts, such as an invoice's `Total` and an upcoming invoice's `AmountDue`, are in the currency's smallest unit, such as
> cents for USD. A `Total` of `500` in EUR is 5 euros. Format them yourself; the package doesn't format money.

<a name="upcoming-invoices"></a>

### Upcoming Invoices

To show what a subscription's next invoice will be, and when:

```go
next, err := subscription.UpcomingInvoice(ctx)
if next != nil {
	fmt.Println(next.Date, next.AmountDue, next.CurrencyCode)
}
```

It's Chargebee's estimate, after discounts and credits. During a trial, it's for the first term. It's `nil` if there won't be
one, because the subscription is paused, has ended, or is set to cancel before then.

<a name="generating-invoice-pdfs"></a>

### Generating Invoice PDFs

To let the user download an invoice as a PDF, redirect them to its link:

```go
link, err := cashier.InvoicePDFURL(ctx, &user, invoiceID)
```

It returns `cashier.ErrInvoiceNotFound` if the invoice isn't the user's. The link expires and works for anyone who has it,
so don't store it.

<a name="paying-invoices"></a>

### Paying Invoices

Chargebee charges a saved card by itself if the customer's automatic collection is on. Otherwise, an invoice stays
`payment_due` until the user pays it. To let them, redirect them to Chargebee's payment page, which lists everything that
they owe:

```go
link, err := cashier.PaymentURL(ctx, &user, "https://your-app.com/dashboard")
```

The URL is optional. Users return to it once they've paid. If you pass `""`, they stay on Chargebee's page, so open the
link in a new tab.

> [!WARNING]
> **Only some ports work.** Chargebee accepts a return URL on port 80, 443, 8080, or 8443. Any other, such as
> `http://localhost:8000`, fails with `redirect_url : Only [443, 80, 8443, 8080] ports are allowed`. Pass `""` there, or
> run your app on port 8443. The checkout and the billing portal don't have this limit.

A user with unpaid invoices can still be [`Subscribed`](#checking-subscription-status).

<a name="other-chargebee-calls"></a>

## Other Chargebee Calls

For any other Chargebee call, use the SDK's client:

```go
response, err := cashier.From(ctx).Client().Customer.Retrieve(request)
```

<a name="testing"></a>

## Testing

`cashiertest` replaces Chargebee with a fake in your tests, so they need no Chargebee site. Tell it how to answer the calls
that a test makes, then check what your application asked for:

```go
import "github.com/chargebee/cashier-chargebee-go/cashiertest"

func TestUsersCancelTheirSubscription(t *testing.T) {
	client := tests.New(t)
	fake := cashiertest.New(t, client)
	fake.Answer("POST /api/v2/subscriptions/{id}/cancel_for_items",
		`{"subscription":{"id":"sub_1","status":"non_renewing","cancelled_at":4102444800}}`)
	user := client.Create(factories.User, func(u *models.User) { u.ChargebeeID = new("cb_ada") })
	subscription := cashier.Subscription{UserID: user.ID, ChargebeeID: "sub_1", ChargebeeStatus: "active"}
	if err := model.Create(client.Context(), &subscription); err != nil {
		t.Fatal(err)
	}

	client.ActingAs(&user).Post(fmt.Sprintf("/subscriptions/%d/cancel", subscription.ID), nil).
		AssertRedirect("/dashboard")

	fake.AssertRequested("POST /api/v2/subscriptions/sub_1/cancel_for_items", func(r cashiertest.Request) bool {
		return r.Form.Get("end_of_term") == "true"
	})
}
```

- **Answers:** `Answer` answers requests that match a pattern, such as `GET /api/v2/subscriptions/{id}`, with JSON.
  `Refuse` answers with a `*chargebee.Error`, and `Handle` with your own handler. Anything unanswered gets a 404.
- **Customers:** the fake creates them, as `cus_test_1`, `cus_test_2`, and so on.
- **Checks:** `AssertRequested`, `AssertNotRequested`, and `Requested` check what reached it. A failure lists every request.
- **Webhooks:** `SendWebhook` sends your application an event, with the webhook's credentials.

Keep `CHARGEBEE_DOMAIN` pointing nowhere in your tests' environment, such as `chargebee.invalid`, so a test without the
fake can't reach a real site.

<a name="ai-coding-agents"></a>

## AI Coding Agents

The package has two [Agent Skills](.agents/skills) that teach coding agents to use it:
[`cashier-chargebee-go`](.agents/skills/cashier-chargebee-go/SKILL.md), and
[`cashier-chargebee-go-testing`](.agents/skills/cashier-chargebee-go-testing/SKILL.md) for tests. Copy them into your
application, next to Laravel's own:

```shell
for skill in cashier-chargebee-go cashier-chargebee-go-testing; do
  mkdir -p .agents/skills/$skill
  cat "$(go list -m -f '{{.Dir}}' github.com/chargebee/cashier-chargebee-go)/.agents/skills/$skill/SKILL.md" \
    > .agents/skills/$skill/SKILL.md
done
```

Then list both under Skills in `AGENTS.md`. Copy them again when you update the package.
