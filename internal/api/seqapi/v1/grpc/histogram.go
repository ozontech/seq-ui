package grpc

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/ozontech/seq-ui/internal/api/grpcutil"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
	"github.com/ozontech/seq-ui/tracing"
)

func (a *API) GetHistogram(ctx context.Context, req *seqapi.GetHistogramRequest) (*seqapi.GetHistogramResponse, error) {
	ctx, span := tracing.StartSpan(ctx, "seqapi_v1_get_histogram")
	defer span.End()

	env := types.GetEnvKey(ctx)

	attributes := []attribute.KeyValue{
		{
			Key:   "query",
			Value: attribute.StringValue(req.GetQuery()),
		},
		{
			Key:   "from",
			Value: tracing.TimestampToStringValue(req.GetFrom()),
		},
		{
			Key:   "to",
			Value: tracing.TimestampToStringValue(req.GetTo()),
		},
		{
			Key:   "interval",
			Value: attribute.StringValue(req.GetInterval()),
		},
		{
			Key:   "downsample",
			Value: attribute.IntValue(int(req.GetDownsample())),
		},
	}
	if env != "" {
		attributes = append(attributes, attribute.String("env", env))
	}
	span.SetAttributes(attributes...)

	params := a.paramsByEnv[env]

	resp, err := params.client.GetHistogram(ctx, req)
	if err != nil {
		return nil, grpcutil.ProcessError(err)
	}
	return resp, nil
}
