package cashier

import (
	"context"
	"crypto/rand"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queue"
)

// CreateCustomer is the queued job that creates a new model as a customer in
// Chargebee. The package dispatches it when a T is created.
type CreateCustomer[T any] struct {
	Model T `queue:"model"`
	// IdempotencyKey stays the same across the job's attempts, so a retry
	// after Chargebee created the customer doesn't create a second one.
	IdempotencyKey string

	skip bool
}

func queueCreateCustomer[T any](e model.Created[T]) CreateCustomer[T] {
	billable, ok := any(&e.Model).(Model)

	return CreateCustomer[T]{
		Model:          e.Model,
		IdempotencyKey: rand.Text(),
		skip:           ok && billable.billable().HasChargebeeID(),
	}
}

// JobName keeps jobs that are already queued working if the type moves.
func (CreateCustomer[T]) JobName() string { return "cashier.create-customer" }

// ShouldQueue skips models that were created with a Chargebee ID, such as
// imported ones.
func (j CreateCustomer[T]) ShouldQueue() bool { return !j.skip }

// JobOptions retries the job, in case Chargebee is unreachable.
func (CreateCustomer[T]) JobOptions() queue.Options {
	return queue.Options{
		Tries:   5,
		Backoff: []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute},
		Timeout: 30 * time.Second,
	}
}

// Handle creates the customer, unless the model got one while the job waited.
func (j CreateCustomer[T]) Handle(ctx context.Context) error {
	if billable, ok := any(&j.Model).(Model); ok && billable.billable().HasChargebeeID() {
		return nil
	}
	_, err := createAsCustomer(ctx, &j.Model, j.IdempotencyKey)

	return err
}
