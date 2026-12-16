# Cashier for Chargebee (Laravel for Go)

The [Laravel for Go](https://laravel.com/go) counterpart of
[cashier-chargebee](https://github.com/chargebee/cashier-chargebee). It creates a
customer in Chargebee for each new user, and clears the user's `chargebee_id` when that customer is deleted in Chargebee.

Needs Go 1.27 and `go.laravel.com` v0.3.0 (Laravel for Go is in beta).

## Installation

```shell
go get github.com/chargebee/cashier-chargebee-go
```

Set your site and API key in `.env`. The application doesn't start without them:

```ini
CHARGEBEE_SITE=acme-test
CHARGEBEE_API_KEY=test_...
```

Embed `cashier.Billable` in your user model, and describe its customer:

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

`chargebee` is `github.com/chargebee/chargebee-go/v4`.

Install the package in `bootstrap/app.go`, then run `laravel migrate` to add `chargebee_id` to `users`:

```go
Packages: []laravel.Package{cashier.New[models.User]()},
```

## How it works

`model.Create` dispatches `model.Created[models.User]`, and the package queues a `cashier.CreateCustomer` job for it.
The job creates the customer and stores its ID in `chargebee_id`.

- A queue worker must be running (`laravel dev` starts one).
- The job gets 5 tries, with one idempotency key across them, so a retry doesn't create a second customer.
- Users rolled back with their transaction, or created with a `ChargebeeID`, are skipped.
- Writes that don't dispatch model events, such as `db.Table` inserts and seeders with `WithoutEvents`, are skipped.

For users that existed before you installed the package:

```go
customer, err := cashier.CreateAsCustomer(ctx, &user)
```

It returns `cashier.ErrCustomerAlreadyCreated` if the user already has a `chargebee_id`.

## Webhooks

When a customer is deleted in Chargebee, the `customer_deleted` webhook clears the `chargebee_id` of their user, as
Cashier for PHP does. The user stays. The package adds the route, `POST /chargebee/webhook`.

Choose a username and password, and set them in `.env`. Every webhook gets a `401` until you do:

```ini
CASHIER_WEBHOOK_USERNAME=chargebee
CASHIER_WEBHOOK_PASSWORD=a-long-random-password
```

Then, in Chargebee, go to **Settings > Configure Chargebee > API Keys and Webhooks > Webhooks** and add a webhook:

- URL: `https://your-app.com/chargebee/webhook`. In development, use a tunnel's URL, such as ngrok's.
- Basic authentication: the same username and password.
- API version: V2.
- Events: Customer Deleted. Add any others that your own listeners handle.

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

## Other calls

For any other Chargebee call, use the SDK's client:

```go
response, err := cashier.From(ctx).Client().Customer.Retrieve(request)
```

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `CHARGEBEE_SITE` | | Your site's name |
| `CHARGEBEE_API_KEY` | | Your site's API key |
| `CHARGEBEE_DOMAIN` | `chargebee.com` | Another API domain, such as a fake server's |
| `CHARGEBEE_PROTOCOL` | `https` | Used only with `CHARGEBEE_DOMAIN` |
| `CASHIER_WEBHOOK_USERNAME` | | The webhook's basic auth username |
| `CASHIER_WEBHOOK_PASSWORD` | | The webhook's basic auth password |
| `CASHIER_PATH` | `chargebee` | The prefix of the webhook's URL |

If your billable model isn't in `users`, set its table:

```go
cashier.New[models.Team](func(cfg *cashier.Config) { cfg.Table = "teams" })
```

## Testing

```shell
go test ./...
```
