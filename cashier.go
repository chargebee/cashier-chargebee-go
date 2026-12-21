// Package cashier connects a Laravel for Go application to Chargebee.
//
// Install it with your billable model in bootstrap/app.go, and every model
// created with model.Create is also created as a customer in Chargebee. When
// the customer is deleted in Chargebee, its webhook clears the model's
// chargebee_id. A model that implements [CustomerReceiver] also takes changes
// made to its customer there. New subscriptions are stored, and [Subscriptions]
// returns them:
//
//	Packages: []laravel.Package{cashier.New[models.User]()},
package cashier

import (
	"context"
	"errors"
	"strings"

	"github.com/chargebee/chargebee-go/v4"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Config is the package's settings.
type Config struct {
	// Site is the Chargebee site's name, such as acme-test for
	// acme-test.chargebee.com. CHARGEBEE_SITE sets it.
	Site string
	// APIKey is the site's full-access API key. CHARGEBEE_API_KEY sets it.
	APIKey string
	// Region is where the site's data is hosted: us, eu, or au. Only
	// cashier:listen-webhook uses it. CHARGEBEE_REGION sets it.
	Region string
	// Domain replaces chargebee.com in API URLs, for a Chargebee development
	// environment or a fake server. CHARGEBEE_DOMAIN sets it.
	Domain string
	// Protocol is https unless CHARGEBEE_PROTOCOL sets it. It applies only
	// when Domain is set.
	Protocol string
	// Table is the billable model's table, which the package's migration adds
	// chargebee_id to. It is users unless set in code.
	Table string
	// Path is the prefix of the webhook's URL, /<path>/webhook. It is
	// chargebee unless CASHIER_PATH sets it.
	Path string
	// Webhook holds the credentials that Chargebee sends with each webhook.
	// Webhooks are rejected until both are set.
	Webhook WebhookConfig
}

// WebhookConfig is the basic auth username and password of the webhook.
type WebhookConfig struct {
	// Username is set by CASHIER_WEBHOOK_USERNAME.
	Username string
	// Password is set by CASHIER_WEBHOOK_PASSWORD.
	Password string
}

// Cashier talks to Chargebee for an application. Install it with
// [laravel.Options.Packages], and retrieve it with [From].
type Cashier struct {
	configure          []func(cfg *Config)
	onCreated          laravel.Listener
	unlinkCustomer     func(ctx context.Context, id string) error
	updateFromCustomer func(ctx context.Context, id string) error
	saveSubscription   func(ctx context.Context, id string) error
	checkKey           func() error
	client             *chargebee.Client
	config             Config
}

// New returns the package for the billable model T, which embeds [Billable]
// and has a ChargebeeCustomer method. Each configure function changes the
// settings that the package read from the environment.
func New[T any, PT interface {
	*T
	Model
}](configure ...func(cfg *Config)) *Cashier {
	return &Cashier{
		configure:          configure,
		onCreated:          laravel.ListenQueued(queueCreateCustomer[T]),
		unlinkCustomer:     unlinkCustomer[T],
		updateFromCustomer: updateFromCustomer[T],
		saveSubscription:   saveSubscription[T],
		checkKey:           checkKey[T],
	}
}

// Register installs the package in an application.
func (c *Cashier) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		Site:     env.String("CHARGEBEE_SITE", ""),
		APIKey:   env.String("CHARGEBEE_API_KEY", ""),
		Region:   env.String("CHARGEBEE_REGION", ""),
		Domain:   env.String("CHARGEBEE_DOMAIN", ""),
		Protocol: env.String("CHARGEBEE_PROTOCOL", "https"),
		Table:    "users",
		Path:     env.String("CASHIER_PATH", "chargebee"),
		Webhook: WebhookConfig{
			Username: env.String("CASHIER_WEBHOOK_USERNAME", ""),
			Password: env.String("CASHIER_WEBHOOK_PASSWORD", ""),
		},
	}
	for _, change := range c.configure {
		change(&cfg)
	}
	if cfg.Site == "" || cfg.APIKey == "" {
		return errors.New("cashier: Chargebee isn't configured: set CHARGEBEE_SITE and CHARGEBEE_API_KEY")
	}

	if err := c.checkKey(); err != nil {
		return err
	}

	// The SDK's own retries stay off, because they wait without watching the
	// context. The queued job retries instead.
	c.client = chargebee.NewClient(&chargebee.ClientConfig{
		ApiKey:          cfg.APIKey,
		SiteName:        cfg.Site,
		ChargebeeDomain: cfg.Domain,
		Protocol:        cfg.Protocol,
		UserAgentSuffix: userAgentSuffix,
	})

	c.config = cfg

	app.Services(c)
	app.Migrations(addChargebeeID(cfg.Table), createSubscriptions(), createSubscriptionItems())
	app.Listeners(c.onCreated)
	app.Commands(&listenWebhook{cashier: c, hasAppURL: env.String("APP_URL", "") != ""})
	app.Bare(func(route *routing.Router, _ *config.Config) {
		// A customer with many subscriptions has more fields than the default limit.
		route.Post("/"+strings.Trim(cfg.Path, "/")+"/webhook", c.handleWebhook).
			Limits(web.Limits{Fields: web.NoLimit}).
			Name("chargebee.webhook")
	})

	return nil
}

// From returns the Cashier that ctx's application installed.
func From(ctx context.Context) *Cashier {
	return laravel.ServicesOf[*Cashier](ctx)
}

// Client returns the Chargebee SDK's client for the application's site, for
// calls that the package doesn't make itself.
func (c *Cashier) Client() *chargebee.Client {
	return c.client
}
