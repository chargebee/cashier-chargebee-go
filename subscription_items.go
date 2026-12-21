package cashier

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// SubscriptionItem is one of a subscription's item prices: its plan, an addon,
// or a charge, as the application last heard of it from Chargebee.
//
// Charges are only there while Chargebee keeps them on the subscription. One
// that's charged straight away never is. One that waits for an event, such as
// a setup fee charged when a trial ends, stays after it's charged.
type SubscriptionItem struct {
	ID             int64 `json:"id"`
	SubscriptionID int64 `json:"subscription_id"`
	// ChargebeePrice is the item price ID.
	ChargebeePrice string             `json:"chargebee_price"`
	ItemType       chargebee.ItemType `json:"item_type"`
	Quantity       int32              `json:"quantity"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
}

// TableName keeps the table's name the same if the type is renamed.
func (SubscriptionItem) TableName() string { return "subscription_items" }

// ErrSubscriptionItemNotFound is returned by [Subscription.FindItem] for an
// item price that the subscription doesn't have. It wraps the framework's
// not-found error, so web.Fail answers it with a 404.
var ErrSubscriptionItemNotFound = errors.New("cashier: the subscription has no such item price")

// Items returns the subscription's plan, addons, and charges, oldest first,
// from the application's database.
func (s Subscription) Items(ctx context.Context) ([]SubscriptionItem, error) {
	items, err := model.Query[SubscriptionItem]().WhereEq("subscription_id", s.ID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("cashier: reading the subscription's items: %w", err)
	}

	return items, nil
}

// FindItem returns the subscription's item with the item price ID, from the
// application's database. It returns [ErrSubscriptionItemNotFound] if the
// subscription doesn't have it.
func (s Subscription) FindItem(ctx context.Context, itemPriceID string) (*SubscriptionItem, error) {
	found, err := model.Query[SubscriptionItem]().
		WhereEq("subscription_id", s.ID).
		WhereEq("chargebee_price", itemPriceID).
		First(ctx)
	if _, ok := errors.AsType[*db.NotFoundError](err); ok {
		return nil, fmt.Errorf("%w: %w", ErrSubscriptionItemNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("cashier: finding the subscription's item: %w", err)
	}

	return &found, nil
}

// HasPrice reports whether the subscription has an item with one of the item
// price IDs, whether it's the plan, an addon, or a charge, from the
// application's database. It doesn't check that the subscription is
// [Subscription.Valid].
func (s Subscription) HasPrice(ctx context.Context, itemPriceIDs ...string) (bool, error) {
	if len(itemPriceIDs) == 0 {
		return false, nil
	}
	has, err := model.Query[SubscriptionItem]().
		WhereEq("subscription_id", s.ID).
		WhereIn("chargebee_price", itemPriceIDs).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("cashier: checking the subscription's items: %w", err)
	}

	return has, nil
}

// saveItems stores the subscription's items as Chargebee has them, and deletes
// the ones that it no longer has.
func saveItems(ctx context.Context, subscriptionID int64, items []*chargebee.SubscriptionSubscriptionItem) error {
	rows := make([]SubscriptionItem, 0, len(items))
	prices := make([]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, SubscriptionItem{
			SubscriptionID: subscriptionID,
			ChargebeePrice: item.ItemPriceId,
			ItemType:       item.ItemType,
			Quantity:       item.Quantity,
		})
		prices = append(prices, item.ItemPriceId)
	}

	removed := model.Query[SubscriptionItem]().WhereEq("subscription_id", subscriptionID)
	if len(prices) > 0 {
		removed = removed.WhereNotIn("chargebee_price", prices)
	}
	if _, err := removed.Delete(ctx); err != nil {
		return fmt.Errorf("cashier: deleting the subscription's removed items: %w", err)
	}
	if _, err := model.Upsert(ctx, rows, []string{"subscription_id", "chargebee_price"}); err != nil {
		return fmt.Errorf("cashier: saving the subscription's items: %w", err)
	}

	return nil
}
