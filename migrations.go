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
