package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
)

// CodeInvalidLimit is the stable error code for a limit outside 1..maxLimit or not a number.
const CodeInvalidLimit = "request.invalid_limit"

type handlers struct {
	svc *app.Service
	clk clock.Clock
}

// Handlers only translate: decode, call the service, map. Errors are returned, never written here.

func (h *handlers) createCustomer(w http.ResponseWriter, r *http.Request) error {
	var req CreateCustomerRequest
	if err := httpx.DecodeJSON(w, r, &req, 0); err != nil {
		return err
	}
	c, err := h.svc.CreateCustomer(r.Context(), ToCreateCustomerInput(req))
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusCreated, ToCustomerResponse(c))
}

func (h *handlers) getCustomer(w http.ResponseWriter, r *http.Request) error {
	c, err := h.svc.GetCustomer(r.Context(), r.PathValue("customer_id"))
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, ToCustomerResponse(c))
}

func (h *handlers) listCustomers(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}
	ks, err := parseKeyset(q)
	if err != nil {
		return err
	}
	page, err := h.svc.ListCustomers(r.Context(), app.ListCustomersInput{Query: q.Get("query"), Keyset: ks, Limit: limit})
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, ToCustomerList(page))
}

func (h *handlers) createInvoice(w http.ResponseWriter, r *http.Request) error {
	var req CreateInvoiceRequest
	if err := httpx.DecodeJSON(w, r, &req, 0); err != nil {
		return err
	}
	in, err := ToCreateInvoiceInput(req)
	if err != nil {
		return err
	}
	inv, err := h.svc.CreateInvoice(r.Context(), in)
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusCreated, ToInvoiceResponse(inv, h.clk.Now()))
}

func (h *handlers) getInvoice(w http.ResponseWriter, r *http.Request) error {
	inv, err := h.svc.GetInvoice(r.Context(), r.PathValue("invoice_id"))
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, ToInvoiceResponse(inv, h.clk.Now()))
}

func (h *handlers) listInvoices(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}
	ks, err := parseKeyset(q)
	if err != nil {
		return err
	}
	in := app.ListInvoicesInput{
		CustomerID: q.Get("customer_id"), Status: q.Get("status"), Number: q.Get("number"), Keyset: ks, Limit: limit,
	}
	if raw := q.Get("overdue"); raw != "" {
		if raw != "true" && raw != "false" {
			return errx.NewInvalid(app.CodeInvalidInput, "the request is not valid",
				errx.FieldError{Field: "overdue", Code: "invalid_bool", Message: "must be true or false"})
		}
		b := raw == "true"
		in.Overdue = &b
	}
	page, err := h.svc.ListInvoices(r.Context(), in)
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, ToInvoiceList(page, h.clk.Now()))
}

func (h *handlers) recordPayment(w http.ResponseWriter, r *http.Request) error {
	var req RecordPaymentRequest
	if err := httpx.DecodeJSON(w, r, &req, 0); err != nil {
		return err
	}
	inv, _, err := h.svc.RecordPayment(r.Context(), ToRecordPaymentInput(r.PathValue("invoice_id"), req))
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusCreated, ToInvoiceResponse(inv, h.clk.Now()))
}

func (h *handlers) voidInvoice(w http.ResponseWriter, r *http.Request) error {
	inv, err := h.svc.VoidInvoice(r.Context(), r.PathValue("invoice_id"))
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, ToInvoiceResponse(inv, h.clk.Now()))
}

// parseLimit reads ?limit: absent means defaultLimit; anything but a whole number in
// 1..maxLimit is request.invalid_limit (422). The service adds its own +1 look-ahead row.
func parseLimit(q url.Values) (int, error) {
	raw := q.Get("limit")
	if raw == "" {
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxLimit {
		return 0, errx.NewInvalid(CodeInvalidLimit, "limit must be a whole number from 1 to 200",
			errx.FieldError{Field: "limit", Code: "out_of_range", Message: "must be between 1 and 200"}).WithStatus(http.StatusUnprocessableEntity)
	}
	return n, nil
}

// parseKeyset decodes ?cursor; absent means from the start.
func parseKeyset(q url.Values) (ports.Keyset, error) {
	raw := q.Get("cursor")
	if raw == "" {
		return ports.Keyset{}, nil
	}
	at, id, err := DecodeCursor(raw)
	if err != nil {
		return ports.Keyset{}, err
	}
	return ports.Keyset{AfterCreatedAt: at, AfterID: id}, nil
}
