# Cashier for Chargebee (Laravel for Go)

## Introduction

Cashier for Chargebee provides an expressive, fluent interface to [Chargebee's](https://chargebee.com) subscription billing
services for [Laravel for Go](https://laravel.com/go) applications. It handles the boilerplate subscription billing code you
are dreading writing. It creates a Chargebee customer for each user, sells subscriptions through Chargebee's hosted checkout,
and keeps them in your database with webhooks. It can also cancel, resume, and swap subscriptions, change their quantities,
manage trials, list invoices, and open the billing portal. A fake Chargebee lets you test all of it.

It's the Go counterpart of [Cashier for Chargebee for Laravel](https://github.com/chargebee/cashier-chargebee).

## Official Documentation

Documentation for Cashier for Chargebee can be found [here](DOCUMENTATION.md).

## Quick Start

Cashier needs Go 1.27 and `go.laravel.com` v0.3.0. Laravel for Go is in beta.

```shell
go get github.com/chargebee/cashier-chargebee-go
```

Set your Chargebee site and API key in `.env`:

```ini
CHARGEBEE_SITE=acme-test
CHARGEBEE_API_KEY=test_...
```

Embed `cashier.Billable` in your user model, install the package in `bootstrap/app.go`, and run `laravel migrate`:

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

```go
Packages: []laravel.Package{cashier.New[models.User]()},
```

Then send users to Chargebee's checkout:

```go
link, err := cashier.CheckoutURL(ctx, &user, "https://your-app.com/dashboard", "basic-usd-monthly")
```

Read the [documentation](DOCUMENTATION.md) for webhooks, subscriptions, invoices, and testing.

## Contributing

Read [CONTEXT.md](CONTEXT.md) first. It has the decisions behind the package, what we learned about Chargebee, and how to
add a feature. Changes are listed in [CHANGELOG.md](CHANGELOG.md).

```shell
go test ./...
```

The tests use a fake Chargebee, so they need no site or API key.

## Security Vulnerabilities

Please review [our security policy](SECURITY.md) on how to report security vulnerabilities. Don't open an issue or a pull
request for one.

## License

Cashier for Chargebee (Laravel for Go) is open-sourced software licensed under the [MIT license](LICENSE.md).

## Credits

This package follows [Cashier for Chargebee for Laravel](https://github.com/chargebee/cashier-chargebee), which is an adapted
version for Chargebee of the [Laravel Cashier](https://github.com/laravel/cashier) package created by
[Taylor Otwell](https://github.com/taylorotwell). We sincerely thank Taylor and all the contributors of these packages for
their contributions.
