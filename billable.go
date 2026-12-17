package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// ErrCustomerAlreadyCreated is returned when a model that already has a
// Chargebee customer is created as one again.
var ErrCustomerAlreadyCreated = errors.New("cashier: the model is already a Chargebee customer")

// Billable holds a model's link to its Chargebee customer. Embed it in the
// billable model:
//
//	type User struct {
//		ID int64 `json:"id"`
//		cashier.Billable
//	}
type Billable struct {
	ChargebeeID *string `json:"chargebee_id"`
}

// HasChargebeeID reports whether the model is a Chargebee customer.
func (b *Billable) HasChargebeeID() bool {
	return b.ChargebeeID != nil
}

func (b *Billable) billable() *Billable {
	return b
}

// Model is implemented by a pointer to a model that embeds [Billable] and
// describes its customer.
type Model interface {
	// ChargebeeCustomer returns the details that the model's customer is
	// created with, and that [SyncCustomer] updates. For custom fields,
	// implement [CustomFielder].
	ChargebeeCustomer() *chargebee.CustomerCreateRequest

	billable() *Billable
}

// CreateAsCustomer creates a saved model as a customer in Chargebee and stores
// the customer's ID in the model's chargebee_id column. It returns
// [ErrCustomerAlreadyCreated] if the model already has one.
//
// New models are created as customers automatically. Call CreateAsCustomer for
// those that existed before the package was installed.
func CreateAsCustomer[T any, PT interface {
	*T
	Model
}](ctx context.Context, m PT) (*chargebee.Customer, error) {
	return createAsCustomer(ctx, (*T)(m), "")
}

func createAsCustomer[T any](ctx context.Context, m *T, idempotencyKey string) (*chargebee.Customer, error) {
	billable, ok := any(m).(Model)
	if !ok {
		return nil, fmt.Errorf("cashier: %T isn't billable: embed cashier.Billable and add a ChargebeeCustomer method", *m)
	}
	if billable.billable().HasChargebeeID() {
		return nil, ErrCustomerAlreadyCreated
	}

	request := billable.ChargebeeCustomer()
	addCustomFields(request, billable)
	request.SetContext(ctx)
	if idempotencyKey != "" {
		request.SetIdempotencyKey(idempotencyKey)
	}
	response, err := From(ctx).Client().Customer.Create(request)
	if err != nil {
		return nil, fmt.Errorf("cashier: creating the Chargebee customer: %w", err)
	}
	if response.Customer == nil || response.Customer.Id == "" {
		return nil, errors.New("cashier: Chargebee's response has no customer")
	}

	if err := model.Update(ctx, m, db.Values{"chargebee_id": response.Customer.Id}); err != nil {
		return nil, fmt.Errorf("cashier: storing the Chargebee customer %s: %w", response.Customer.Id, err)
	}

	return response.Customer, nil
}
