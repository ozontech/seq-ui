package http

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/attribute"

	"github.com/ozontech/seq-ui/internal/api/httputil"
	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/common"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
	"github.com/ozontech/seq-ui/tracing"
)

// serveCancelAsyncSearch go doc.
//
//	@Router		/seqapi/v1/async_search/{id}/cancel [post]
//	@ID			seqapi_v1_cancel_async_search
//	@Tags		seqapi_v1
//	@Param		id		path		string			true	"search id"
//	@Param		env		query		string			false	"Environment"
//	@Success	200		{object}	nil				"A successful response"
//	@Failure	default	{object}	httputil.Error	"An unexpected error response"
//	@Security	bearer
func (a *API) serveCancelAsyncSearch(w http.ResponseWriter, r *http.Request) {
	wr := httputil.NewWriter(w)
	env := types.GetEnvKey(r.Context())
	svc := a.getParams(env).asyncSvc

	if svc == nil {
		wr.Error(types.ErrAsyncSearchesDisabled, http.StatusBadRequest)
		return
	}

	ctx, span := tracing.StartSpan(r.Context(), "seqapi_v1_cancel_async_search")
	defer span.End()

	searchID := chi.URLParam(r, "id")
	if err := common.CheckUUID(searchID, "id"); err != nil {
		wr.Error(err, http.StatusBadRequest)
		return
	}

	attributes := []attribute.KeyValue{
		{
			Key:   "search_id",
			Value: attribute.StringValue(searchID),
		},
	}
	if env != "" {
		attributes = append(attributes, attribute.String("env", env))
	}
	span.SetAttributes(attributes...)

	_, err := svc.CancelAsyncSearch(ctx, &seqapi.CancelAsyncSearchRequest{SearchId: searchID})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, types.ErrPermissionDenied) {
			status = http.StatusUnauthorized
		}
		wr.Error(err, status)
		return
	}

	w.WriteHeader(http.StatusOK)
}
