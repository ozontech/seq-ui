package seqdb

import (
	"context"

	"google.golang.org/protobuf/proto"

	httputil "github.com/ozontech/seq-ui/internal/api/httputil"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

// PolicyClient is a decorator over Client that enforces PDP access policy
// for synchronous log-reading operations. When the access policy service is
// disabled (nil or without a PDP client) requests pass through unchanged.
type PolicyClient struct {
	Client

	policySvc *accesspolicy.Service
}

// NewPolicyClient wraps the underlying client with PDP authorization.
func NewPolicyClient(client Client, policySvc *accesspolicy.Service) *PolicyClient {
	return &PolicyClient{
		Client:    client,
		policySvc: policySvc,
	}
}

func (c *PolicyClient) Search(ctx context.Context, req *seqapi.SearchRequest) (*seqapi.SearchResponse, error) {
	effective, err := c.effectiveQuery(ctx, req.GetQuery(), req.GetResources())
	if err != nil {
		return nil, err
	}
	if req != nil && effective != req.GetQuery() {
		req = proto.Clone(req).(*seqapi.SearchRequest)
		req.Query = effective
	}
	return c.Client.Search(ctx, req)
}

func (c *PolicyClient) GetAggregation(ctx context.Context, req *seqapi.GetAggregationRequest) (*seqapi.GetAggregationResponse, error) {
	effective, err := c.effectiveQuery(ctx, req.GetQuery(), req.GetResources())
	if err != nil {
		return nil, err
	}
	if req != nil && effective != req.GetQuery() {
		req = proto.Clone(req).(*seqapi.GetAggregationRequest)
		req.Query = effective
	}
	return c.Client.GetAggregation(ctx, req)
}

func (c *PolicyClient) GetHistogram(ctx context.Context, req *seqapi.GetHistogramRequest) (*seqapi.GetHistogramResponse, error) {
	effective, err := c.effectiveQuery(ctx, req.GetQuery(), req.GetResources())
	if err != nil {
		return nil, err
	}
	if req != nil && effective != req.GetQuery() {
		req = proto.Clone(req).(*seqapi.GetHistogramRequest)
		req.Query = effective
	}
	return c.Client.GetHistogram(ctx, req)
}

func (c *PolicyClient) Export(ctx context.Context, req *seqapi.ExportRequest, w *httputil.ChunkedWriter) error {
	effective, err := c.effectiveQuery(ctx, req.GetQuery(), req.GetResources())
	if err != nil {
		return err
	}
	if req != nil && effective != req.GetQuery() {
		req = proto.Clone(req).(*seqapi.ExportRequest)
		req.Query = effective
	}
	return c.Client.Export(ctx, req, w)
}

// effectiveQuery combines the user query with the enforced access policy.
// When the policy is disabled the user query is returned unchanged.
func (c *PolicyClient) effectiveQuery(ctx context.Context, query string, resources []string) (string, error) {
	if !c.policySvc.Enabled() {
		return query, nil
	}
	effective, _, err := c.policySvc.AuthorizeQuery(ctx, query, resources)
	if err != nil {
		return "", err
	}
	return effective, nil
}
