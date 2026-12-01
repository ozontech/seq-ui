package seqdb

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"

	"github.com/ozontech/seq-ui/internal/app/types"
	mock_pdp "github.com/ozontech/seq-ui/internal/pkg/client/pdp/mock"
	pdpapi "github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	mock_seqdb "github.com/ozontech/seq-ui/internal/pkg/client/seqdb/mock"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

func TestPolicyClient_Search(t *testing.T) {
	policySvc := testPolicy(t)

	t.Run("enabled query is replaced", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		delegate := mock_seqdb.NewMockClient(ctrl)
		policyClient := NewPolicyClient(delegate, policySvc)

		req := &seqapi.SearchRequest{Query: "service:api", Resources: []string{"db1"}}
		want := proto.Clone(req).(*seqapi.SearchRequest)
		want.Query = `(service:api) and ("database":"db1" and "level":"error")`

		delegate.EXPECT().Search(gomock.Any(), want).Return(&seqapi.SearchResponse{}, nil)

		resp, err := policyClient.Search(policyCtx(), req)
		require.NoError(t, err)
		require.Equal(t, &seqapi.SearchResponse{}, resp)

		// The original request must not be mutated.
		require.Equal(t, "service:api", req.Query)
	})

	t.Run("disabled passes through", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		delegate := mock_seqdb.NewMockClient(ctrl)
		policyClient := NewPolicyClient(delegate, nil)

		req := &seqapi.SearchRequest{Query: "service:api"}
		delegate.EXPECT().Search(gomock.Any(), req).Return(&seqapi.SearchResponse{}, nil)

		_, err := policyClient.Search(context.Background(), req)
		require.NoError(t, err)
	})

	t.Run("denied is forbidden", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		deniedSvc := accesspolicy.New(pdpClient, "database", "database")
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: false}, nil)

		// The delegate must not be called on denial.
		policyClient := NewPolicyClient(mock_seqdb.NewMockClient(ctrl), deniedSvc)

		_, err := policyClient.Search(policyCtx(), &seqapi.SearchRequest{
			Query:     "service:api",
			Resources: []string{"db1"},
		})
		require.Error(t, err)
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})
}

func TestPolicyClient_Passthrough(t *testing.T) {
	policySvc := testPolicy(t)
	ctrl := gomock.NewController(t)
	delegate := mock_seqdb.NewMockClient(ctrl)
	policyClient := NewPolicyClient(delegate, policySvc)

	t.Run("start async search is not decorated", func(t *testing.T) {
		req := &seqapi.StartAsyncSearchRequest{Query: "service:api"}
		delegate.EXPECT().StartAsyncSearch(gomock.Any(), req).
			Return(&seqapi.StartAsyncSearchResponse{}, nil)

		_, err := policyClient.StartAsyncSearch(policyCtx(), req)
		require.NoError(t, err)
	})

	t.Run("get event is not decorated", func(t *testing.T) {
		req := &seqapi.GetEventRequest{Id: "id"}
		delegate.EXPECT().GetEvent(gomock.Any(), req).Return(&seqapi.GetEventResponse{}, nil)

		_, err := policyClient.GetEvent(policyCtx(), req)
		require.NoError(t, err)
	})
}

func TestPolicyClient_ErrorMapping(t *testing.T) {
	policySvc := testPolicy(t)

	t.Run("unauthenticated", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		policyClient := NewPolicyClient(mock_seqdb.NewMockClient(ctrl), policySvc)

		_, err := policyClient.Search(context.Background(), &seqapi.SearchRequest{
			Query:     "service:api",
			Resources: []string{"db1"},
		})
		require.ErrorIs(t, err, types.ErrUnauthenticated)
	})

	t.Run("empty resources", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		policyClient := NewPolicyClient(mock_seqdb.NewMockClient(ctrl), policySvc)

		_, err := policyClient.Search(policyCtx(), &seqapi.SearchRequest{Query: "service:api"})
		require.ErrorIs(t, err, types.ErrInvalidRequestField)
	})

	t.Run("pdp failure", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		svc := accesspolicy.New(pdpClient, "database", "database")
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(nil, context.DeadlineExceeded)
		policyClient := NewPolicyClient(mock_seqdb.NewMockClient(ctrl), svc)

		_, err := policyClient.Search(policyCtx(), &seqapi.SearchRequest{
			Query:     "service:api",
			Resources: []string{"db1"},
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func testPolicy(t *testing.T) *accesspolicy.Service {
	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		AnyTimes().
		Return(&pdpapi.CheckAccessResponse{
			Allowed: true,
			Scope: &pdpapi.AccessScope{Predicates: []*pdpapi.Predicate{
				{Conditions: []*pdpapi.ScopeCondition{{Field: "level", Value: "error"}}},
			}},
		}, nil)
	return accesspolicy.New(pdpClient, "database", "database")
}

func policyCtx() context.Context {
	return types.SetUserKey(context.Background(), "user")
}
