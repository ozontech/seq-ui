package grpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/test"
	"github.com/ozontech/seq-ui/internal/app/types"
	mock_pdp "github.com/ozontech/seq-ui/internal/pkg/client/pdp/mock"
	"github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

func TestGetAccessibleObjectsListDisabled(t *testing.T) {
	t.Parallel()

	api := setupTestAPI(test.APITestData{})

	resp, err := api.GetAccessibleObjectsList(
		types.SetUserKey(context.Background(), "john"),
		&seqapi.GetAccessibleObjectsListRequest{},
	)
	require.NoError(t, err)
	require.Equal(t, &seqapi.GetAccessibleObjectsListResponse{Enabled: false}, resp)
}

func TestGetAccessibleObjectsListEnabled(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().ListAccessibleObjects(gomock.Any(), "john", "database").
		Return(&pdpapi.ListAccessibleObjectsResponse{
			Objects: []*pdpapi.AccessibleObject{
				{Name: "payments"},
				{Name: "search"},
			},
		}, nil)

	api := setupTestAPI(test.APITestData{})
	api.policySvc = accesspolicy.New(pdpClient, "database", "database")

	resp, err := api.GetAccessibleObjectsList(
		types.SetUserKey(context.Background(), "john"),
		&seqapi.GetAccessibleObjectsListRequest{},
	)
	require.NoError(t, err)
	require.Equal(t, &seqapi.GetAccessibleObjectsListResponse{
		Enabled: true,
		Objects: []string{"payments", "search"},
	}, resp)
}

func TestGetAccessibleObjectsListUnauthenticated(t *testing.T) {
	t.Parallel()

	api := setupTestAPI(test.APITestData{})

	_, err := api.GetAccessibleObjectsList(context.Background(), &seqapi.GetAccessibleObjectsListRequest{})
	require.Error(t, err)
	require.Equal(t, codes.Unauthenticated, status.Code(err))
}

func TestGetAccessibleObjectsListPDPError(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().ListAccessibleObjects(gomock.Any(), "john", "database").
		Return(nil, context.DeadlineExceeded)

	api := setupTestAPI(test.APITestData{})
	api.policySvc = accesspolicy.New(pdpClient, "database", "database")

	_, err := api.GetAccessibleObjectsList(
		types.SetUserKey(context.Background(), "john"),
		&seqapi.GetAccessibleObjectsListRequest{},
	)
	require.Error(t, err)
	require.Equal(t, codes.Unknown, status.Code(err))
}
