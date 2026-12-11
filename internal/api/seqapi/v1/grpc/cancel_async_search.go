package grpc

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ozontech/seq-ui/internal/api/grpcutil"
	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/common"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
	"github.com/ozontech/seq-ui/tracing"
)

func (a *API) CancelAsyncSearch(ctx context.Context, req *seqapi.CancelAsyncSearchRequest) (*seqapi.CancelAsyncSearchResponse, error) {
	env := types.GetEnvKey(ctx)
	svc := a.getParams(env).asyncSvc

	if svc == nil {
		return nil, status.Error(codes.Unimplemented, types.ErrAsyncSearchesDisabled.Error())
	}

	ctx, span := tracing.StartSpan(ctx, "seqapi_v1_cancel_async_search")
	defer span.End()

	if err := common.CheckUUID(req.SearchId, "search_id"); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	attributes := []attribute.KeyValue{
		{
			Key:   "search_id",
			Value: attribute.StringValue(req.SearchId),
		},
	}
	if env != "" {
		attributes = append(attributes, attribute.String("env", env))
	}
	span.SetAttributes(attributes...)

	resp, err := svc.CancelAsyncSearch(ctx, req)
	if err != nil {
		return nil, grpcutil.ProcessError(err)
	}

	return resp, nil
}
