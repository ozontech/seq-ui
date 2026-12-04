package grpc

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
	"github.com/ozontech/seq-ui/tracing"
)

func (a *API) GetLimits(ctx context.Context, _ *seqapi.GetLimitsRequest) (*seqapi.GetLimitsResponse, error) {
	ctx, span := tracing.StartSpan(ctx, "seqapi_v1_get_limits")
	defer span.End()

	env := types.GetEnvKey(ctx)

	attributes := []attribute.KeyValue{}
	if env != "" {
		attributes = append(attributes, attribute.String("env", env))
	}
	span.SetAttributes(attributes...)

	params := a.getParams(env)

	return &seqapi.GetLimitsResponse{
		MaxSearchLimit:            params.options.Limits.MaxSearchLimit,
		MaxExportLimit:            params.options.Limits.MaxExportLimit,
		MaxParallelExportRequests: int32(params.options.Limits.MaxParallelExportRequests),
		MaxAggregationsPerRequest: int32(params.options.Limits.MaxAggregationsPerRequest),
		SeqCliMaxSearchLimit:      int32(params.options.Limits.SeqCLIMaxSearchLimit),
	}, nil
}
