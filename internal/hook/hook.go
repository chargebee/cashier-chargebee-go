// Package hook lets cashiertest reach the parts of the package that it fakes,
// without exporting them from cashier.
package hook

import "github.com/chargebee/chargebee-go/v4"

var (
	// SetClient replaces the Chargebee client of a *cashier.Cashier.
	SetClient func(cashier any, client *chargebee.Client)
	// Webhook returns the webhook's path and credentials of a *cashier.Cashier.
	Webhook func(cashier any) (path, username, password string)
	// UserAgentSuffix is what cashier adds to the SDK's User-Agent header.
	UserAgentSuffix string
)
