package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
)

// ErrInvoiceNotFound is returned when the model has no such invoice, including
// when it belongs to another customer.
var ErrInvoiceNotFound = errors.New("cashier: the invoice doesn't exist or isn't the model's")

// Invoices returns the model's latest 24 invoices from Chargebee, newest first.
// Check each one's Status, because they may be unpaid or voided. Pending ones
// are left out, because their totals can still change. A model without a
// customer has none.
func Invoices(ctx context.Context, m Model) ([]*chargebee.Invoice, error) {
	if !m.billable().HasChargebeeID() {
		return nil, nil
	}

	request := &chargebee.InvoiceListRequest{
		CustomerId: &chargebee.StringFilter{Is: *m.billable().ChargebeeID},
		Status:     &chargebee.EnumFilter{IsNot: string(chargebee.InvoiceStatusPending)},
		SortBy:     &chargebee.SortFilter{Desc: "date"},
		Limit:      new(int32(24)),
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Invoice.List(request)
	if err != nil {
		return nil, fmt.Errorf("cashier: listing the Chargebee invoices: %w", err)
	}

	invoices := make([]*chargebee.Invoice, 0, len(response.List))
	for _, entry := range response.List {
		invoices = append(invoices, entry.Invoice)
	}

	return invoices, nil
}

// InvoicePDFURL returns a link that downloads one of the model's invoices as a
// PDF. It returns [ErrInvoiceNotFound] if the invoice isn't the model's, so the
// ID may come from the user.
//
// Anyone with the link can use it until it expires. Redirect the user to it
// right away, and don't store it.
func InvoicePDFURL(ctx context.Context, m Model, id string) (string, error) {
	if !m.billable().HasChargebeeID() || id == "" {
		return "", ErrInvoiceNotFound
	}

	retrieve := &chargebee.InvoiceRetrieveRequest{}
	retrieve.SetContext(ctx)
	found, err := From(ctx).Client().Invoice.Retrieve(id, retrieve)
	if isNotFound(err) {
		return "", ErrInvoiceNotFound
	}
	if err != nil {
		return "", fmt.Errorf("cashier: retrieving the Chargebee invoice: %w", err)
	}
	if found.Invoice == nil || found.Invoice.CustomerId != *m.billable().ChargebeeID {
		return "", ErrInvoiceNotFound
	}

	request := &chargebee.InvoicePdfRequest{}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Invoice.Pdf(id, request)
	if err != nil {
		return "", fmt.Errorf("cashier: creating the Chargebee invoice's PDF: %w", err)
	}
	if response.Download.DownloadUrl == "" {
		return "", errors.New("cashier: Chargebee's response has no download link")
	}

	return response.Download.DownloadUrl, nil
}
