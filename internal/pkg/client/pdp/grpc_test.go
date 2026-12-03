package pdp

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	mock_pdpapi "github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1/mock"
)

func TestGRPCClient_CheckAccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	apiClient := mock_pdpapi.NewMockAccessPolicyServiceClient(ctrl)
	client := &GRPCClient{client: apiClient, timeout: 2 * time.Second}

	allowedResp := &pdpapi.CheckAccessResponse{
		Allowed: true,
		Scope: &pdpapi.AccessScope{
			Predicates: []*pdpapi.Predicate{{
				Conditions: []*pdpapi.ScopeCondition{{Field: "database", Value: "payments"}},
			}},
		},
	}
	deniedResp := &pdpapi.CheckAccessResponse{Allowed: false, Reason: "no access"}

	gomock.InOrder(
		apiClient.EXPECT().CheckAccess(gomock.Any(), &pdpapi.CheckAccessRequest{
			Identity: &pdpapi.RequestIdentity{Username: "john"},
			Object: &pdpapi.AccessObject{
				Type: "database",
				Name: "payments",
			},
		}).Return(allowedResp, nil),
		apiClient.EXPECT().CheckAccess(gomock.Any(), &pdpapi.CheckAccessRequest{
			Identity: &pdpapi.RequestIdentity{Username: "john"},
			Object: &pdpapi.AccessObject{
				Type: "database",
				Name: "denied-db",
			},
		}).Return(deniedResp, nil),
	)

	resp, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, resp.GetAllowed())
	require.Len(t, resp.GetScope().GetPredicates(), 1)

	resp, err = client.CheckAccess(context.Background(), "john", "database", "denied-db")
	require.NoError(t, err)
	require.False(t, resp.GetAllowed())
}

func TestGRPCClient_ListAccessibleObjects(t *testing.T) {
	ctrl := gomock.NewController(t)
	apiClient := mock_pdpapi.NewMockAccessPolicyServiceClient(ctrl)
	client := &GRPCClient{client: apiClient, timeout: 2 * time.Second}

	listResp := &pdpapi.ListAccessibleObjectsResponse{
		Objects: []*pdpapi.AccessibleObject{
			{
				Name: "payments",
				Scope: &pdpapi.AccessScope{
					Predicates: []*pdpapi.Predicate{{
						Conditions: []*pdpapi.ScopeCondition{{Field: "database", Value: "payments"}},
					}},
				},
			},
		},
	}
	apiClient.EXPECT().ListAccessibleObjects(gomock.Any(), &pdpapi.ListAccessibleObjectsRequest{
		Identity: &pdpapi.RequestIdentity{Username: "john"},
		Type:     "database",
	}).Return(listResp, nil)

	resp, err := client.ListAccessibleObjects(context.Background(), "john", "database")
	require.NoError(t, err)
	require.Len(t, resp.GetObjects(), 1)
	require.Equal(t, "payments", resp.GetObjects()[0].GetName())
}
