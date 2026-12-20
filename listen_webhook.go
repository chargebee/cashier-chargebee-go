package cashier

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/process"
	"go.laravel.com/urls"
)

// listenWebhook is the cashier:listen-webhook command, which has the Chargebee
// CLI forward the site's events to the application during development.
type listenWebhook struct {
	cashier *Cashier
	// hasAppURL is whether .env sets APP_URL.
	hasAppURL bool
	forwardTo string
	events    string
}

func (*listenWebhook) Name() string      { return "cashier:listen-webhook" }
func (*listenWebhook) Aliases() []string { return []string{"cashier:list-webhook"} }
func (*listenWebhook) Description() string {
	return "Forward Chargebee's events to this application with the Chargebee CLI"
}

// Signals traps Ctrl+C, so that the CLI can close its tunnel before it exits.
func (*listenWebhook) Signals() []os.Signal { return console.ShutdownSignals() }

func (c *listenWebhook) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.forwardTo, "forward-to", "", "The URL to forward events to (default: the webhook on APP_URL, or on http://localhost:8000)")
	flags.StringVar(&c.events, "events", "", "Forward only these events, separated by commas")
}

func (c *listenWebhook) Run(ctx context.Context, out *console.Console) error {
	cfg := c.cashier.config
	if cfg.Webhook.Username == "" || cfg.Webhook.Password == "" {
		return errors.New("set CASHIER_WEBHOOK_USERNAME and CASHIER_WEBHOOK_PASSWORD in .env first")
	}

	target := c.forwardTo
	if target == "" && !c.hasAppURL {
		// Laravel's own default, http://localhost, isn't where laravel dev serves.
		target = "http://localhost:8000/" + strings.Trim(cfg.Path, "/") + "/webhook"
	}
	if target == "" {
		var err error
		if target, err = urls.Route(ctx, "chargebee.webhook"); err != nil {
			return err
		}
	}
	args := []string{"listen", "--forward-to", target}
	if c.events != "" {
		args = append(args, "--events", c.events)
	}

	// The CLI ignores its profile's region when it's given a site and key, and
	// reports nothing when it listens in the wrong one.
	if cfg.Region == "" {
		out.Warn("CHARGEBEE_REGION isn't set, so the CLI assumes us. If your site is in another region (eu or au), no events will arrive.")
	}

	// The credentials go in the environment, because other users of the machine
	// can see a program's arguments.
	listener, err := process.Env("CHARGEBEE_SITE", cfg.Site).
		Env("CHARGEBEE_API_KEY", cfg.APIKey).
		Env("CHARGEBEE_REGION", cfg.Region).
		Env("CHARGEBEE_WEBHOOK_BASIC_AUTH", cfg.Webhook.Username+":"+cfg.Webhook.Password).
		Stdout(out.Stdout()).
		Stderr(out.Stderr()).
		Quietly().
		Timeout(0).
		Start(ctx, "chargebee", args...)
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("the Chargebee CLI isn't installed: run npm install -g @chargebee/cli")
	}
	if err != nil {
		return fmt.Errorf("starting the Chargebee CLI: %w", err)
	}

	select {
	case <-out.Signals:
		// The CLI allows itself 3 seconds to close the tunnel. Its exit code
		// doesn't matter once the user has asked it to stop.
		_, _ = listener.Stop(5 * time.Second)
		return nil
	case <-listener.Done():
	}

	result, err := listener.Wait()
	if err != nil {
		return err
	}

	return result.EnsureSuccessful()
}
