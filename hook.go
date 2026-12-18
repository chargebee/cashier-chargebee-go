package cashier

import (
	"strings"

	"github.com/chargebee/chargebee-go/v4"

	"github.com/chargebee/cashier-chargebee-go/internal/hook"
)

func init() {
	hook.UserAgentSuffix = userAgentSuffix
	hook.SetClient = func(c any, client *chargebee.Client) { c.(*Cashier).client = client }
	hook.Webhook = func(c any) (string, string, string) {
		cfg := c.(*Cashier).config
		return "/" + strings.Trim(cfg.Path, "/") + "/webhook", cfg.Webhook.Username, cfg.Webhook.Password
	}
}
