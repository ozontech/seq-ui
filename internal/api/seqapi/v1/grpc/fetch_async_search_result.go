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

func (a *API) FetchAsyncSearchResult(ctx context.Context, req *seqapi.FetchAsyncSearchResultRequest) (*seqapi.FetchAsyncSearchResultResponse, error) {
	env := types.GetEnvKey(ctx)
	svc := a.getParams(env).asyncSvc

	if svc == nil {
		return nil, status.Error(codes.Unimplemented, types.ErrAsyncSearchesDisabled.Error())
	}

	ctx, span := tracing.StartSpan(ctx, "seqapi_v1_fetch_async_search_result")
	defer span.End()

	attributes := []attribute.KeyValue{
		{
			Key:   "search_id",
			Value: attribute.StringValue(req.SearchId),
		},
		{
			Key:   "offset",
			Value: attribute.IntValue(int(req.Offset)),
		},
		{
			Key:   "limit",
			Value: attribute.IntValue(int(req.Limit)),
		},
		{
			Key:   "order",
			Value: attribute.StringValue(string(req.Order)),
		},
	}
	if env != "" {
		attributes = append(attributes, attribute.String("env", env))
	}
	span.SetAttributes(attributes...)

	if err := common.CheckUUID(req.SearchId, "search_id"); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	resp, err := svc.FetchAsyncSearchResult(ctx, req)
	if err != nil {
		return nil, grpcutil.ProcessError(err)
	}

	return resp, nil
}
