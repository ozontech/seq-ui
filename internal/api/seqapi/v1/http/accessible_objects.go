package http

import (
	"net/http"

	"github.com/ozontech/seq-ui/internal/api/httputil"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/tracing"
)

// serveGetAccessibleObjects go doc.
//
//	@Router		/seqapi/v1/accessible_objects [get]
//	@ID			seqapi_v1_get_accessible_objects_list
//	@Tags		seqapi_v1
//	@Param		env		query		string							false	"Environment"
//	@Success	200		{object}	getAccessibleObjectsResponse	"A successful response"
//	@Failure	default	{object}	httputil.Error					"An unexpected error response"
//	@Security	bearer
func (a *API) serveGetAccessibleObjects(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracing.StartSpan(r.Context(), "seqapi_v1_get_accessible_objects_list")
	defer span.End()

	wr := httputil.NewWriter(w)

	if _, err := types.GetUserKey(ctx); err != nil {
		httputil.ProcessError(wr, err)
		return
	}

	policySvc := a.getPolicySvc()

	if !policySvc.Enabled() {
		// PDP authorization is disabled.
		wr.WriteJson(getAccessibleObjectsResponse{Enabled: false})
		return
	}

	objects, err := policySvc.List(ctx)
	if err != nil {
		// PDP failure must not leak any data.
		httputil.ProcessError(wr, err)
		return
	}

	wr.WriteJson(getAccessibleObjectsResponse{
		Enabled: true,
		Objects: objects,
	})
}

type getAccessibleObjectsResponse struct {
	Enabled bool     `json:"enabled"`
	Objects []string `json:"objects,omitempty"`
} //	@name	seqapi.v1.GetAccessibleObjectsListResponse
