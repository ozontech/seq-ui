package asyncsearches

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/ozontech/seq-ui/internal/api/httputil"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/app/types"
	mock_pdp "github.com/ozontech/seq-ui/internal/pkg/client/pdp/mock"
	pdpapi "github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	mock_seqdb "github.com/ozontech/seq-ui/internal/pkg/client/seqdb/mock"
	mock_repository "github.com/ozontech/seq-ui/internal/pkg/repository/mock"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/internal/pkg/service/profiles"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

func TestStartAsyncSearch_Policy(t *testing.T) {
	profiles.Init(func(context.Context, types.GetOrCreateUserProfileRequest) (types.UserProfile, error) {
		return types.UserProfile{ID: 1}, nil
	})
	profiles.SetID("user", 1)

	t.Run("denied does not start search", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: false}, nil)

		repo := mock_repository.NewMockAsyncSearches(ctrl)
		seqDB := mock_seqdb.NewMockClient(ctrl)

		s := &service{
			repo:   repo,
			seqDB:  seqDB,
			policy: accesspolicy.New(pdpClient, "database", "database"),
			cfg:    &config.AsyncSearchOptions{},
		}

		_, err := s.StartAsyncSearch(policyCtx(), &seqapi.StartAsyncSearchRequest{
			Query:     "level:error",
			Resources: []string{"db1"},
		})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("authorized query is effective and resources are saved", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{
				Allowed: true,
				Scope: &pdpapi.AccessScope{Predicates: []*pdpapi.Predicate{
					{Conditions: []*pdpapi.ScopeCondition{{Field: "level", Value: "error"}}},
				}},
			}, nil)

		req := &seqapi.StartAsyncSearchRequest{
			Retention: durationpb.New(time.Hour),
			Query:     "service:api",
			Resources: []string{"db1"},
		}
		wantReq := proto.Clone(req).(*seqapi.StartAsyncSearchRequest)
		wantReq.Query = `(service:api) and ("database":"db1" and "level":"error")`

		seqDB := mock_seqdb.NewMockClient(ctrl)
		seqDB.EXPECT().StartAsyncSearch(gomock.Any(), wantReq).
			Return(&seqapi.StartAsyncSearchResponse{SearchId: "id"}, nil)

		var saved types.SaveAsyncSearchRequest
		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().SaveAsyncSearch(gomock.Any(), gomock.Any()).
			Do(func(_ context.Context, req types.SaveAsyncSearchRequest) { saved = req }).
			Return(nil)

		s := &service{
			repo:   repo,
			seqDB:  seqDB,
			policy: accesspolicy.New(pdpClient, "database", "database"),
			cfg:    &config.AsyncSearchOptions{},
		}

		resp, err := s.StartAsyncSearch(policyCtx(), req)
		require.NoError(t, err)
		require.Equal(t, "id", resp.SearchId)
		require.Equal(t, "id", saved.SearchID)
		require.Equal(t, int64(1), saved.OwnerID)
		require.Equal(t, []string{"db1"}, saved.Resources)
		require.WithinDuration(t, time.Now().Add(time.Hour), saved.ExpiresAt, time.Minute)
	})

	t.Run("empty resources are invalid", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		s := &service{
			seqDB:  mock_seqdb.NewMockClient(ctrl),
			policy: accesspolicy.New(mock_pdp.NewMockClient(ctrl), "database", "database"),
			cfg:    &config.AsyncSearchOptions{},
		}

		_, err := s.StartAsyncSearch(policyCtx(), &seqapi.StartAsyncSearchRequest{
			Query: "level:error",
		})
		require.ErrorIs(t, err, types.ErrInvalidRequestField)
	})

	t.Run("empty resources are allowed when policy is disabled", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		req := &seqapi.StartAsyncSearchRequest{
			Retention: durationpb.New(time.Hour),
			Query:     "level:error",
		}

		seqDB := mock_seqdb.NewMockClient(ctrl)
		seqDB.EXPECT().StartAsyncSearch(gomock.Any(), req).
			Return(&seqapi.StartAsyncSearchResponse{SearchId: "id"}, nil)

		var saved types.SaveAsyncSearchRequest
		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().SaveAsyncSearch(gomock.Any(), gomock.Any()).
			Do(func(_ context.Context, req types.SaveAsyncSearchRequest) { saved = req }).
			Return(nil)

		// A nil policy service means PDP is disabled in the config.
		s := &service{
			repo:   repo,
			seqDB:  seqDB,
			policy: nil,
			cfg:    &config.AsyncSearchOptions{},
		}

		resp, err := s.StartAsyncSearch(policyCtx(), req)
		require.NoError(t, err)
		require.Equal(t, "id", resp.SearchId)
		require.Empty(t, saved.Resources)
	})
}

func TestFetchAsyncSearchResult_Policy(t *testing.T) {
	t.Run("authorized by saved resources", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: true}, nil)

		req := &seqapi.FetchAsyncSearchResultRequest{SearchId: "id"}
		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().GetAsyncSearchById(gomock.Any(), types.GetAsyncSearchByIdRequest{
			SearchID: "id",
		}).Return(types.AsyncSearchInfo{Meta: "meta", Resources: []string{"db1"}}, nil)

		seqDB := mock_seqdb.NewMockClient(ctrl)
		seqDB.EXPECT().FetchAsyncSearchResult(gomock.Any(), req).
			Return(&seqapi.FetchAsyncSearchResultResponse{}, nil)

		s := &service{
			repo:   repo,
			seqDB:  seqDB,
			policy: accesspolicy.New(pdpClient, "database", "database"),
		}

		resp, err := s.FetchAsyncSearchResult(policyCtx(), req)
		require.NoError(t, err)
		require.Equal(t, "meta", resp.Meta)
	})

	t.Run("legacy result is denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().GetAsyncSearchById(gomock.Any(), gomock.Any()).
			Return(types.AsyncSearchInfo{}, nil)

		s := &service{
			repo:   repo,
			seqDB:  mock_seqdb.NewMockClient(ctrl),
			policy: accesspolicy.New(mock_pdp.NewMockClient(ctrl), "database", "database"),
		}

		_, err := s.FetchAsyncSearchResult(policyCtx(), &seqapi.FetchAsyncSearchResultRequest{})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("revoked resource is denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: false}, nil)

		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().GetAsyncSearchById(gomock.Any(), gomock.Any()).
			Return(types.AsyncSearchInfo{Resources: []string{"db1"}}, nil)

		s := &service{
			repo:   repo,
			seqDB:  mock_seqdb.NewMockClient(ctrl),
			policy: accesspolicy.New(pdpClient, "database", "database"),
		}

		_, err := s.FetchAsyncSearchResult(policyCtx(), &seqapi.FetchAsyncSearchResultRequest{})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("legacy result is allowed when policy is disabled", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		req := &seqapi.FetchAsyncSearchResultRequest{SearchId: "id"}

		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().GetAsyncSearchById(gomock.Any(), types.GetAsyncSearchByIdRequest{
			SearchID: "id",
		}).Return(types.AsyncSearchInfo{Meta: "meta"}, nil)

		seqDB := mock_seqdb.NewMockClient(ctrl)
		seqDB.EXPECT().FetchAsyncSearchResult(gomock.Any(), req).
			Return(&seqapi.FetchAsyncSearchResultResponse{}, nil)

		// A nil policy service means PDP is disabled in the config.
		s := &service{
			repo:   repo,
			seqDB:  seqDB,
			policy: nil,
		}

		resp, err := s.FetchAsyncSearchResult(policyCtx(), req)
		require.NoError(t, err)
		require.Equal(t, "meta", resp.Meta)
	})
}

func TestExportAsyncSearch_Policy(t *testing.T) {
	req := &seqapi.ExportAsyncSearchRequest{SearchId: "id"}

	t.Run("authorized by saved resources", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: true}, nil)

		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().GetAsyncSearchById(gomock.Any(), gomock.Any()).
			Return(types.AsyncSearchInfo{Resources: []string{"db1"}}, nil)

		seqDB := mock_seqdb.NewMockClient(ctrl)
		var cw *httputil.ChunkedWriter
		seqDB.EXPECT().ExportAsyncSearch(gomock.Any(), req, cw).Return(nil)

		s := &service{
			repo:   repo,
			seqDB:  seqDB,
			policy: accesspolicy.New(pdpClient, "database", "database"),
		}

		require.NoError(t, s.ExportAsyncSearch(policyCtx(), req, cw))
	})

	t.Run("legacy result is denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().GetAsyncSearchById(gomock.Any(), gomock.Any()).
			Return(types.AsyncSearchInfo{}, nil)

		s := &service{
			repo:   repo,
			seqDB:  mock_seqdb.NewMockClient(ctrl),
			policy: accesspolicy.New(mock_pdp.NewMockClient(ctrl), "database", "database"),
		}

		err := s.ExportAsyncSearch(policyCtx(), req, nil)
		require.ErrorIs(t, err, types.ErrPermissionDenied)
		require.False(t, errors.Is(err, types.ErrNotFound))
	})

	t.Run("legacy result is allowed when policy is disabled", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockAsyncSearches(ctrl)
		repo.EXPECT().GetAsyncSearchById(gomock.Any(), gomock.Any()).
			Return(types.AsyncSearchInfo{}, nil)

		seqDB := mock_seqdb.NewMockClient(ctrl)
		var cw *httputil.ChunkedWriter
		seqDB.EXPECT().ExportAsyncSearch(gomock.Any(), req, cw).Return(nil)

		// A nil policy service means PDP is disabled in the config.
		s := &service{
			repo:   repo,
			seqDB:  seqDB,
			policy: nil,
		}

		require.NoError(t, s.ExportAsyncSearch(policyCtx(), req, cw))
	})
}

func policyCtx() context.Context {
	return types.SetUserKey(context.Background(), "user")
}
