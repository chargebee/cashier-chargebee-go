# Changelog

Add each change that users of the package will notice under an **Unreleased** heading at the top, in the pull request that
makes it. Start that heading if it isn't there.

## v0.1.0-beta.1 (2026-12-21)

The first beta. It needs Go 1.27, `go.laravel.com` v0.3.0, and a Chargebee site with Product
Catalog 2.0.

### Customers

- Creates a Chargebee customer for each new user, in a queued job. `CreateAsCustomer` does it for existing users.
- `SyncCustomer` sends a user's changes to Chargebee, including custom fields from `CustomFielder`.
- `CustomerReceiver` takes changes made in Chargebee.
- `BillingPortalURL` links to Chargebee's self-serve portal.

### Subscriptions

- `CheckoutURL` and `Checkout` sell subscriptions through Chargebee's checkout, with trials, coupons, and quantities.
- `Subscriptions`, `FindSubscription`, `Subscribed`, and `SubscribedToPrice` read them from the application's database.
  `FindSubscription` only finds the user's own.
- `Subscription` has `Valid`, `OnTrial`, `HasExpiredTrial`, `Recurring`, `Cancelled`, `OnGracePeriod`, `Ended`, and `Paused`.
- Its methods change it in Chargebee: `Cancel`, `CancelAt`, and `CancelNow` cancel it, and `RemoveScheduledCancellation` undoes
  the first two.
- `Swap` changes the plan, and `UpdateQuantity` the quantity, with `Prorate` or `NoProrate`. `Swap` keeps the subscription's
  addons.
- `AddPrice`, `UpdateItemQuantity`, and `RemovePrice` add, change, and remove addons.
- `ExtendTrial` and `EndTrial` change a trial.
- A `subscription_items` table keeps each subscription's plan, addons, and charges. `Subscription.Items`, `FindItem`, and
  `HasPrice` read them. Run `laravel migrate` to create it. Existing subscriptions get their plan straight away, and their
  addons and charges with their next webhook.

### Invoices

- `Invoices`, `InvoicePDFURL`, and `Subscription.UpcomingInvoice` show what was and will be billed.
- `PaymentURL` links to Chargebee's page for paying unpaid invoices.
- `InvoicePrice` and `Tab` charge a user once, outside any subscription: for charge item prices, custom amounts, or both.
  `ErrNoPaymentMethod` says the user has no saved card to charge.

### Webhooks

- Adds `POST /chargebee/webhook`, which keeps customers and subscriptions up to date, and dispatches `WebhookReceived` for
  every event.
- `laravel cashier:listen-webhook` forwards a test site's events during development.

### Testing

- `cashiertest` replaces Chargebee with a fake in an application's tests. It answers what each test tells it to, creates
  customers, records every request, and sends webhooks.

### For AI coding agents

- An [Agent Skill](.agents/skills/cashier-chargebee-go/SKILL.md) that teaches them to use the package, and
  [another](.agents/skills/cashier-chargebee-go-testing/SKILL.md) for testing with `cashiertest`.
