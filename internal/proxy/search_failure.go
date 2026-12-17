package proxy

import (
	"context"
	"errors"
	"net/http"

	"example.com/kibana-victorialogs-adapter/internal/backend"
)

// Keep query text and backend diagnostics out of client-visible errors.
// Elastic transport retries 502/503/504. A confirmed execution deadline
// is terminal, while capacity and transport failures retain gateway status.
func (p *Proxy) searchFailure(ctx context.Context, err error) searchOutcome {
	if budgetErr := searchBudgetError(ctx); budgetErr != nil {
		err = budgetErr
	}
	if errors.Is(err, context.Canceled) {
		return searchOutcome{status: http.StatusBadRequest, typ: "task_cancelled_exception", msg: "Search cancelled"}
	}
	p.incBackendErrors(backendVL)
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, backend.ErrQueryTimeout):
		return searchOutcome{status: http.StatusInternalServerError, typ: "timeout_exception", msg: "Search exceeded its time limit. Try a shorter time range."}
	case errors.Is(err, backend.ErrQueryQueue):
		return searchOutcome{status: http.StatusBadGateway, msg: "Search backend queue is full"}
	case errors.Is(err, backend.ErrTransport):
		return searchOutcome{status: http.StatusBadGateway, msg: "Cannot reach search backend"}
	default:
		return searchOutcome{status: http.StatusBadGateway, msg: "Search backend request failed"}
	}
}

func (p *Proxy) writeSearchFailure(w http.ResponseWriter, r *http.Request, err error) {
	out := p.searchFailure(r.Context(), err)
	writeTypedJSONError(w, out.status, out.typ, out.msg)
}

func (p *Proxy) completedSearch(ctx context.Context, out searchOutcome) searchOutcome {
	if out.status == http.StatusOK {
		if err := searchBudgetError(ctx); err != nil {
			return p.searchFailure(ctx, err)
		}
	}
	return out
}
