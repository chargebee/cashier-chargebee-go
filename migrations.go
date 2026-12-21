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

// createSubscriptionItems creates subscription_items, and gives each existing
// subscription its plan, so it has items before its next webhook. Its addons
// and charges are saved then.
func createSubscriptionItems() db.Migration {
	return db.Migration{
		Name: "2026_12_21_000001_create_subscription_items_table",
		Run: func(ctx context.Context) error {
			err := schema.Create(ctx, "subscription_items", func(t *schema.Blueprint) {
				t.ID()
				t.ForeignID("subscription_id").Constrained().CascadeOnDelete()
				t.String("chargebee_price")
				t.String("item_type")
				t.Integer("quantity")
				t.Timestamps()
				t.Unique("subscription_id", "chargebee_price")
			})
			if err != nil {
				return err
			}

			plans := db.Table("subscriptions").
				SelectRaw("id, chargebee_price, 'plan', quantity, created_at, updated_at").
				Where("chargebee_price", "<>", "")
			_, err = db.Table("subscription_items").InsertUsing(ctx,
				[]string{"subscription_id", "chargebee_price", "item_type", "quantity", "created_at", "updated_at"}, plans)

			return err
		},
	}
}
