package cashier_test

import (
	"context"
	"testing"

	"github.com/chargebee/chargebee-go/v4"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"github.com/chargebee/cashier-chargebee-go"
)

// Member has columns for a built-in field, a custom field, metadata, and one
// that Chargebee doesn't know about.
type Member struct {
	ID                          int64
	Name, Phone, Tier, Referrer string
	Theme                       string
	cashier.Billable
}

func (m *Member) ChargebeeCustomer() *chargebee.CustomerCreateRequest {
	return &chargebee.CustomerCreateRequest{
		FirstName:    m.Name,
		Phone:        m.Phone,
		InvoiceNotes: "Thanks, " + m.Name,
		MetaData:     map[string]any{"referrer": m.Referrer},
	}
}

func (m *Member) ChargebeeCustomFields() map[string]string {
	return map[string]string{"cf_tier": m.Tier}
}

func (m *Member) FromChargebeeCustomer(customer *chargebee.Customer) db.Values {
	return db.Values{"phone": customer.Phone, "tier": customer.CustomFields.Get("cf_tier")}
}

func TestAModelWithItsOwnFields(t *testing.T) {
	_, fake := newApp(t) // Only for its fake Chargebee.
	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver},
		Migrations: []db.Migration{{
			Name: "0001_01_01_000000_create_members_table",
			Run: func(ctx context.Context) error {
				return schema.Create(ctx, "members", func(table *schema.Blueprint) {
					table.ID()
					for _, column := range []string{"name", "phone", "tier", "referrer", "theme"} {
						table.String(column).Default("")
					}
				})
			},
		}},
		Packages: []laravel.Package{cashier.New[Member](func(c *cashier.Config) { c.Table = "members" })},
	}, laraveltest.Env(fake.env), laraveltest.RefreshDatabase)
	ctx := client.Context()

	// Creating the model sends them.
	ada := Member{Name: "Ada", Phone: "1", Tier: "gold", Referrer: "Grace", Theme: "dark"}
	if err := model.Create(ctx, &ada); err != nil {
		t.Fatal(err)
	}
	assertSent := func(want map[string]string) {
		t.Helper()
		form := fake.forms[len(fake.forms)-1]
		for name, value := range want {
			if !form.Has(name) || form.Get(name) != value {
				t.Errorf("got %s %q, want %q", name, form[name], value)
			}
		}
		if form.Has("theme") || form.Has("Theme") {
			t.Errorf("sent a column that the model didn't return: %v", form)
		}
	}
	assertSent(map[string]string{"phone": "1", "cf_tier": "gold", "invoice_notes": "Thanks, Ada", "meta_data": `{"referrer":"Grace"}`})

	// So does syncing it, and an empty custom field is cleared.
	ada.ChargebeeID, ada.Phone, ada.Tier = new("cb_123"), "2", ""
	if _, err := cashier.SyncCustomer(ctx, &ada); err != nil {
		t.Fatal(err)
	}
	assertSent(map[string]string{"phone": "2", "cf_tier": "", "invoice_notes": "Thanks, Ada", "meta_data": `{"referrer":"Grace"}`})

	// A change in Chargebee comes back, and leaves the application's own column.
	fake.customer = `{"id":"cb_123","phone":"3","cf_tier":"silver"}`
	sendWebhook(client, "chargebee", "secret",
		`{"api_version":"v2","event_type":"customer_changed","content":{"customer":{"id":"cb_123"}}}`).AssertOK()
	got, err := model.Query[Member]().First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Phone != "3" || got.Tier != "silver" || got.Theme != "dark" {
		t.Errorf("got %+v, want Chargebee's phone and tier, and the old theme", got)
	}
}
