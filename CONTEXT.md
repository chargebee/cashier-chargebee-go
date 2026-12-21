# Context for developing this package

What isn't obvious from the code: why it is the way it is, what we learned about Chargebee, and how we add to it. Read it
before you change the package. To **use** the package, read [DOCUMENTATION.md](DOCUMENTATION.md).

## What this is

The [Laravel for Go](https://laravel.com/go) (`go.laravel.com`) counterpart of
[cashier-chargebee](https://github.com/chargebee/cashier-chargebee), the PHP package. It isn't for Goravel, which is another
framework.

- **PHP is the reference for behaviour.** Read its version of a feature first. Where this package differs on purpose, say so
  in the doc comment, DOCUMENTATION.md, or [below](#where-it-differs-from-php).
- **Keep it small.** Wrap what most applications need. For the rest, `cashier.From(ctx).Client()` is the SDK's client.
- A separate sample application shows every feature in a browser. It builds against a local copy of this repository, so the
  checked-out branch must have what it uses.

## How it's built

| File | What's in it |
| --- | --- |
| `cashier.go` | `New`, the settings, and `Register`, which adds the migrations, listener, command, and webhook route |
| `billable.go`, `create_customer.go` | `Billable`, `Model`, and the queued job that creates customers |
| `sync_customer.go`, `customer_changed.go` | Sending customers' changes, and receiving them |
| `checkout.go`, `payment.go`, `billing_portal.go` | Links to Chargebee's hosted pages |
| `subscription.go` | The `subscriptions` table's model, its checks, and saving it from webhooks |
| `cancel_subscription.go`, `swap_subscription.go`, `quantity.go`, `trial.go` | Changing a subscription |
| `subscription_items.go` | The `subscription_items` table's model: a subscription's plan, addons, and charges |
| `change_items.go` | Adding, changing, and removing addons |
| `invoices.go`, `upcoming_invoice.go` | Invoices, and the estimate of the next one |
| `tab.go` | Single charges: `InvoicePrice` and `Tab` |
| `webhook.go`, `listen_webhook.go` | The webhook, and the command that forwards events during development |
| `migrations.go` | `chargebee_id` on the model's table, and `subscriptions` |
| `cashiertest/` | The fake Chargebee for applications' tests |
| `hook.go`, `internal/hook/` | What `cashiertest` changes in a `Cashier`, without exporting it from `cashier` |

### Decisions

- **Changing a subscription is a method on it:** `subscription.Cancel(ctx)`. Everything about a user is a function that takes
  a context, then the user: `cashier.SyncCustomer(ctx, &user)`, because the package can't add methods to the app's type. `cashier.New[T]` keeps the billable type,
  so that webhooks and jobs can query it.
- **Optional behaviour is an optional interface** on the model, such as `CustomFielder`. Optional settings are fields of a
  struct, such as `Checkout`, or functions that change the SDK's request, such as `Prorate`.
- **A webhook retrieves the customer or subscription** instead of trusting the event's copy, because events arrive late, out
  of order, and more than once.
- **Changing a subscription also saves Chargebee's answer,** so the page after it is right before the webhook arrives.
- **A subscription's methods don't check whose it is.** Each doc comment says so. `FindSubscription` is the safe way to load
  one that a request names.
- **Say what costs money.** Send the choice to Chargebee explicitly, or document that the site's settings decide.
- **`cashiertest` swaps the SDK's client after the application starts,** through `internal/hook`, rather than with a
  `CHARGEBEE_DOMAIN` that each test sets. Applications keep one test environment, and `cashier` exports no setter that
  production code could misuse.
- **Creating a customer is idempotent.** The job keeps one idempotency key across its attempts. The SDK's retries are off,
  because they ignore the context.
- **Every item is stored, and the plan twice.** `subscription_items` has the plan, addons, and charges, as PHP's does, with
  `item_type`, which PHP doesn't store. `subscriptions` keeps the plan's `chargebee_price` and `quantity` too, so the status
  checks and `SubscribedToPrice` read one row. Every save of a subscription's items replaces them all, in a transaction with
  the subscription, except a cancel's answer, which can't change them.
- **Charges are only items while Chargebee keeps them.** One charged straight away never appears in `subscription_items`.
  One that waits for an event, such as `subscription_activation`, stays after it's charged, and `charged_items` records that.
  Checked on a test site in December 2026.
- **Deleting a customer in Chargebee keeps the user,** as in PHP. It clears `chargebee_id` and marks their subscriptions as
  cancelled, because Chargebee sends no events for those.

### Where it differs from PHP

- `resume()` un-pauses in PHP, so undoing a cancellation is `Subscription.RemoveScheduledCancellation`.
- `OnTrial` and `OnGracePeriod` also need a valid status. PHP looks only at the dates.
- `Subscription.Swap` keeps the trial and the addons. PHP's `swap()` ends the trial, and replaces every price.
- `Subscription.AddPrice` adds only addons, and `RemovePrice` refuses to remove the plan, as PHP refuses to remove the last
  price.
- Subscriptions have no `type`. Checks look at all of the user's.
- There's no `cashier:create-webhook`. Production webhooks are added in Chargebee, and development uses
  `cashier:listen-webhook`.

## What we learned about Chargebee

Each of these was seen on a real test site in December 2026. Check again before relying on one for something new.

**Customers**

- Unknown parameters, including misspelled `cf_` fields, are ignored without an error.
- Updating `meta_data` replaces all of it. An omitted field keeps its value, and a blank one clears it.
- The VAT number and billing address need `update_billing_info`. A VAT number also needs a billing country.

**Checkout and hosted pages**

- A bad coupon is refused when the checkout is created. The error's `param` is `coupon_ids[0]`, or `subscription[coupon]` if it
  isn't for that plan. Two coupons of the same type are refused without a `param`.
- `collect_now` (`PaymentURL`) accepts only the ports 80, 443, 8080, and 8443 in `redirect_url`. The other pages take any.
- The portal needs a setting in each site, or fails with `portal_access_disabled_for_api`.

**Changing subscriptions**

- A plan can only change within its item family.
- Changing the plan without `trial_end` ends the trial. Changing the quantity doesn't.
- A flat-fee plan is refused with a quantity, and any other is refused without one. `Subscription.Swap` looks up the new plan
  to know which it is.
- Without proration, more seats, or a dearer plan with the same billing period, are free until the next renewal.
- A trial that's over ignores a new `trial_end`. One that's set to cancel fails with "Billing cycle cannot be lesser than 1".
- Cancelling now without `unbilled_charges_option` or `credit_option_for_current_term_charges` uses the site's settings.
- `update_for_items` without `replace_items_list` adds or changes only the items it's given. Given a plan, it replaces the
  plan, keeps the addons, and removes the charges, including one waiting for an event. It also undoes a scheduled
  cancellation. Changing or adding an addon keeps the cancellation.
- An item can only be removed with `replace_items_list`. A quantity of 0 is refused.
- With `replace_items_list`, a charge sent back with only its ID is **billed again straight away**. Sent with its
  `charge_on_option=on_event`, `charge_on_event`, and `charge_once`, it isn't, whether it's billed or waiting. An item that's
  sent back keeps its custom price and the trial. The subscription keeps a scheduled cancellation.
- An item billed for a limited number of terms wasn't checked: `billing_cycles` might restart if it's sent back, or the item
  might bill forever if it isn't. `RemovePrice` refuses when the subscription has one.
- A monthly addon can stay on a yearly plan, and is then billed for the whole year: 12 times its monthly price. At
  checkout, a monthly addon with a weekly plan is refused: "terms are incompatible".
- `invoices/create_for_charge_items_and_charges` takes only charge item prices: a plan or an addon is refused, with
  `charge item price must be present`. A flat fee refuses a quantity above 1, and item prices in two currencies are refused.
  `charges` need `currency_code` even next to item prices, and a description each.
- With automatic collection on and no card, it's refused with `payment_method_not_present`, and no invoice is made. With it
  off, the invoice is `payment_due`. A declined card gives a `payment_due` invoice and no error. Saving a card turns
  automatic collection on. The same idempotency key returns the first invoice, and charges nothing more.
- A paid invoice can't be deleted, but deleting its customer removes it, which is how the probes clean up.
- At checkout, a flat-fee item price takes a quantity of 1 or none, and refuses more. Any other needs one, of at least 1.
  `Checkout` sends 1 unless `Quantities` says otherwise, so it never needs to look up the pricing model.

These were checked on a test site in December 2026.
  Subscriptions with a contract term need `contract_term_cancel_option` instead.
- `renewal_estimate` has no `invoice_estimate` if the subscription won't renew.

**The API**

- Simultaneous `POST` requests about one customer got a `429`, even for estimates. Simultaneous `GET` requests didn't.
- A deleted subscription may still be returned for a few seconds.
- A used coupon is archived when you delete it.
- The docs are Markdown if you add `.md` to a page's URL. The index is <https://apidocs.chargebee.com/llms.txt>.

**The Chargebee CLI**

- `chargebee listen` needs 1.5.7 or later to send the webhook's username and password.
- It assumes the `us` region. In the wrong one, it says "Ready!" and no events arrive.

**The Go SDK (v4)**

- Empty fields are omitted. `request.AddParam` sends blank or extra ones.
- Set the context with `request.SetContext(ctx)`.
- `Customer.CustomFields` is nil on a `Customer` that wasn't decoded from JSON, and `Get` then panics.

## Adding a feature

1. **Branch from `main`,** and keep the pull request small. Group tiny, related changes.
2. **Read PHP's version** and Chargebee's docs.
3. **Try the API calls on a test site first,** especially for charges, trials, and subscriptions that are set to cancel. Use
   temporary customers, and delete them. Never put a site's name, key, or data in this repository.
4. **Write it with tests.** `newApp` in `cashier_test.go` starts an application with a fake Chargebee. Check the exact request,
   the given and stored model, and that a failure changes nothing. That fake is the package's own: `cashiertest` is for
   applications. If the feature makes a new call, add it to the testing skill's table.
5. **Update the docs in the same pull request:** the doc comments, [DOCUMENTATION.md](DOCUMENTATION.md), [CHANGELOG.md](CHANGELOG.md), and the
   [agent skills](.agents/skills). Add what you learned about Chargebee here.
6. **Show it in the sample application,** and copy the skills there. Merge this repository's pull request first.

Before pushing:

```shell
gofmt -l . && go mod tidy -diff && go vet ./... && go test -race ./...
```

## Releasing

Versions follow [semantic versioning](https://semver.org). The first will be a beta, `v0.1.0-beta.1`.

1. Set `Version` in `version.go`, without the `v`, such as `0.1.0-beta.1`.
2. In the changelog, rename **Unreleased** to the version and date, and start a new one.
3. Tag `main` with the same version and a `v`, such as `v0.1.0-beta.1`, and publish a GitHub release. Mark a beta as a pre-release.

## What's left

**If someone needs it:** coupons on existing subscriptions, invoices older than the latest 24, payment intents, refunds, managing saved cards,
subscribing with a saved card, trials without a subscription, and guest checkout.

**Decided against for now:** usage-based billing, feature access by plan, customer credit balances, and tax options.

**Not yet tried on a real site:** renewals, failed payments, pausing and resuming, and reaching a scheduled cancellation's date.
