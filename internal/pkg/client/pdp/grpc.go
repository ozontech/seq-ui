package pdp

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
)

// Params is the gRPC client configuration.
// The connection is always plaintext.
type Params struct {
	Addr    string
	Timeout time.Duration
}

// GRPCClient is the gRPC implementation of Client.
// Transport errors are returned as errors, an `allowed=false` decision
// is a regular response. Retries are not performed in the first version.
type GRPCClient struct {
	client  pdpapi.AccessPolicyServiceClient
	timeout time.Duration
}

// NewGRPCClient creates a new plaintext gRPC PDP client.
func NewGRPCClient(_ context.Context, params Params) (*GRPCClient, error) {
	conn, err := grpc.NewClient(params.Addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}

	return &GRPCClient{
		client:  pdpapi.NewAccessPolicyServiceClient(conn),
		timeout: params.Timeout,
	}, nil
}

// CheckAccess implements Client.
func (c *GRPCClient) CheckAccess(
	ctx context.Context,
	username, objectType, objectName string,
) (*pdpapi.CheckAccessResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	return c.client.CheckAccess(ctx, &pdpapi.CheckAccessRequest{
		Identity: &pdpapi.RequestIdentity{Username: username},
		Object: &pdpapi.AccessObject{
			Type: objectType,
			Name: objectName,
		},
	})
}

// ListAccessibleObjects implements Client.
func (c *GRPCClient) ListAccessibleObjects(
	ctx context.Context,
	username, objectType string,
) (*pdpapi.ListAccessibleObjectsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	return c.client.ListAccessibleObjects(ctx, &pdpapi.ListAccessibleObjectsRequest{
		Identity: &pdpapi.RequestIdentity{Username: username},
		Type:     objectType,
	})
}
