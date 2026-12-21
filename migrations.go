package cashier

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func addChargebeeID(table string) db.Migration {
	return db.Migration{
		Name: "2026_12_16_000001_add_chargebee_id_to_" + table,
		Run: func(ctx context.Context) error {
			return schema.Alter(ctx, table, func(t *schema.Blueprint) {
				t.String("chargebee_id").Nullable().Index()
			})
		},
	}
}

func createSubscriptions() db.Migration {
	return db.Migration{
		Name: "2026_12_17_000001_create_subscriptions_table",
		Run: func(ctx context.Context) error {
			return schema.Create(ctx, "subscriptions", func(t *schema.Blueprint) {
				t.ID()
				t.ForeignID("user_id").Index()
				t.String("chargebee_id").Unique()
				t.String("chargebee_status")
				t.String("chargebee_price")
				t.Integer("quantity")
				t.Timestamp("trial_ends_at").Nullable()
				t.Timestamp("ends_at").Nullable()
				t.Timestamps()
			})
		},
	}
}
