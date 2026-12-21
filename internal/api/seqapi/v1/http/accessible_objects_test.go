package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/test"
	"github.com/ozontech/seq-ui/internal/app/types"
	mock_pdp "github.com/ozontech/seq-ui/internal/pkg/client/pdp/mock"
	"github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
)

func TestServeGetAccessibleObjectsDisabled(t *testing.T) {
	t.Parallel()

	api := setupTestAPI(test.APITestData{})

	req := httptest.NewRequest(http.MethodGet, "/seqapi/v1/accessible_objects", http.NoBody).
		WithContext(types.SetUserKey(context.Background(), "john"))
	w := httptest.NewRecorder()

	api.serveGetAccessibleObjects(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"enabled":false}`, w.Body.String())
}

func TestServeGetAccessibleObjectsEnabled(t *testing.T) {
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

	req := httptest.NewRequest(http.MethodGet, "/seqapi/v1/accessible_objects", http.NoBody).
		WithContext(types.SetUserKey(context.Background(), "john"))
	w := httptest.NewRecorder()

	api.serveGetAccessibleObjects(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"enabled":true,"objects":["payments","search"]}`, w.Body.String())
}

func TestServeGetAccessibleObjectsUnauthenticated(t *testing.T) {
	t.Parallel()

	api := setupTestAPI(test.APITestData{})

	req := httptest.NewRequest(http.MethodGet, "/seqapi/v1/accessible_objects", http.NoBody)
	w := httptest.NewRecorder()

	api.serveGetAccessibleObjects(w, req)

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestServeGetAccessibleObjectsPDPError(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().ListAccessibleObjects(gomock.Any(), "john", "database").
		Return(nil, context.DeadlineExceeded)

	api := setupTestAPI(test.APITestData{})
	api.policySvc = accesspolicy.New(pdpClient, "database", "database")

	req := httptest.NewRequest(http.MethodGet, "/seqapi/v1/accessible_objects", http.NoBody).
		WithContext(types.SetUserKey(context.Background(), "john"))
	w := httptest.NewRecorder()

	api.serveGetAccessibleObjects(w, req)

	require.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestServeGetAccessibleObjectsAfterReload(t *testing.T) {
	t.Parallel()

	data := test.APITestData{}
	api := setupTestAPI(data)
	req := httptest.NewRequest(http.MethodGet, "/seqapi/v1/accessible_objects", http.NoBody).
		WithContext(types.SetUserKey(context.Background(), "john"))

	// PDP authorization is disabled until the config is reloaded.
	w := httptest.NewRecorder()
	api.serveGetAccessibleObjects(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"enabled":false}`, w.Body.String())

	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().ListAccessibleObjects(gomock.Any(), "john", "database").
		Return(&pdpapi.ListAccessibleObjectsResponse{
			Objects: []*pdpapi.AccessibleObject{{Name: "payments"}},
		}, nil)

	api.Reload(
		context.Background(),
		&data.Cfg,
		map[string]seqdb.Client{},
		accesspolicy.New(pdpClient, "database", "database"),
	)

	w = httptest.NewRecorder()
	api.serveGetAccessibleObjects(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"enabled":true,"objects":["payments"]}`, w.Body.String())
}
