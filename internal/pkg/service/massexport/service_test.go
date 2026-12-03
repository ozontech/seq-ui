package massexport

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/ozontech/seq-ui/internal/app/types"
	mock_pdp "github.com/ozontech/seq-ui/internal/pkg/client/pdp/mock"
	pdpapi "github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/internal/pkg/service/massexport/sessionstore"
)

func TestStartExport_Policy(t *testing.T) {
	t.Run("denied does not start", func(t *testing.T) {
		policy := newPolicy(t, false)
		store := newFakeSessionStore()
		s := &exportService{sessionStore: store, policy: policy, partLength: time.Hour}

		_, err := s.StartExport(policyCtx(), types.StartExportRequest{
			Query:     "level:error",
			Resources: []string{"db1"},
		})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
		require.False(t, store.startedCalled())
	})

	t.Run("empty resources are invalid", func(t *testing.T) {
		policy := newPolicy(t, true)
		store := newFakeSessionStore()
		s := &exportService{sessionStore: store, policy: policy, partLength: time.Hour}

		_, err := s.StartExport(policyCtx(), types.StartExportRequest{Query: "level:error"})
		require.ErrorIs(t, err, types.ErrInvalidRequestField)
		require.False(t, store.startedCalled())
	})

	t.Run("unauthenticated is rejected", func(t *testing.T) {
		policy := newPolicy(t, true)
		store := newFakeSessionStore()
		s := &exportService{sessionStore: store, policy: policy, partLength: time.Hour}

		_, err := s.StartExport(context.Background(), types.StartExportRequest{
			Query:     "level:error",
			Resources: []string{"db1"},
		})
		require.ErrorIs(t, err, types.ErrUnauthenticated)
		require.False(t, store.startedCalled())
	})

	t.Run("starts when policy is disabled", func(t *testing.T) {
		store := newFakeSessionStore()
		fileStore := &fakeFileStore{done: make(chan struct{})}
		// A nil policy service means PDP is disabled in the config.
		s := &exportService{
			sessionStore: store,
			fileStore:    fileStore,
			policy:       nil,
			partLength:   time.Hour,
			workersCount: 1,
			startCtx:     context.Background(),
		}

		at := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
		resp, err := s.StartExport(policyCtx(), types.StartExportRequest{
			Query: "level:error",
			From:  at,
			To:    at,
			Name:  "job",
		})
		require.NoError(t, err)
		require.NotEmpty(t, resp.SessionID)
		<-fileStore.done

		started := store.startedInfo()
		require.Equal(t, "level:error", started.Query)
		require.Empty(t, started.Resources)
		require.Equal(t, "user", started.UserID)
	})

	t.Run("effective query is saved", func(t *testing.T) {
		policy := newPolicy(t, true)
		store := newFakeSessionStore()
		fileStore := &fakeFileStore{done: make(chan struct{})}
		s := &exportService{
			sessionStore: store,
			fileStore:    fileStore,
			policy:       policy,
			partLength:   time.Hour,
			workersCount: 1,
			startCtx:     context.Background(),
		}

		at := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
		resp, err := s.StartExport(policyCtx(), types.StartExportRequest{
			Query:     "message:some",
			Resources: []string{"db1"},
			From:      at,
			To:        at,
			Name:      "job",
		})
		require.NoError(t, err)
		require.NotEmpty(t, resp.SessionID)
		<-fileStore.done

		started := store.startedInfo()
		require.Equal(t, `(message:some) and ("database":"db1")`, started.Query)
		require.Equal(t, []string{"db1"}, started.Resources)
		require.Equal(t, "user", started.UserID)
	})
}

func TestCheckExport_Policy(t *testing.T) {
	t.Run("allowed resources", func(t *testing.T) {
		policy := newPolicy(t, true)
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:                  "job#user#export#job",
			UserID:              "user",
			FileStorePathPrefix: "user/job",
			Resources:           []string{"db1"},
		})
		s := &exportService{sessionStore: store, policy: policy, urlPrefix: "http://files"}

		info, err := s.CheckExport(policyCtx(), "job#user#export#job")
		require.NoError(t, err)
		require.Equal(t, "http://files/user/job/links", info.Links)
	})

	t.Run("revoked resources", func(t *testing.T) {
		policy := newPolicy(t, false)
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:        "job#user#export#job",
			UserID:    "user",
			Resources: []string{"db1"},
		})
		s := &exportService{sessionStore: store, policy: policy}

		_, err := s.CheckExport(policyCtx(), "job#user#export#job")
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("legacy record", func(t *testing.T) {
		policy := newPolicy(t, true)
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{ID: "job#user#export#job", UserID: "user"})
		s := &exportService{sessionStore: store, policy: policy, urlPrefix: "http://files"}

		_, err := s.CheckExport(policyCtx(), "job#user#export#job")
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("other user", func(t *testing.T) {
		policy := newPolicy(t, true)
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:        "job#other#export#job",
			UserID:    "other",
			Resources: []string{"db1"},
		})
		s := &exportService{sessionStore: store, policy: policy}

		_, err := s.CheckExport(policyCtx(), "job#other#export#job")
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("other user legacy record is allowed when policy is disabled", func(t *testing.T) {
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:                  "job#other#export#job",
			UserID:              "other",
			FileStorePathPrefix: "other/job",
		})
		// A nil policy service means PDP is disabled in the config.
		s := &exportService{sessionStore: store, policy: nil, urlPrefix: "http://files"}

		info, err := s.CheckExport(policyCtx(), "job#other#export#job")
		require.NoError(t, err)
		require.Equal(t, "http://files/other/job/links", info.Links)
	})
}

func TestGetAll_Policy(t *testing.T) {
	policy := newPolicy(t, true)
	store := newFakeSessionStore()
	store.setInfo(types.ExportInfo{
		ID:        "job#user#export#job",
		UserID:    "user",
		Resources: []string{"db1"},
	})
	store.setInfo(types.ExportInfo{
		ID:        "job#other#export#job",
		UserID:    "other",
		Resources: []string{"db1"},
	})

	s := &exportService{sessionStore: store, policy: policy, urlPrefix: "http://files"}
	values, err := s.GetAll(policyCtx())
	require.NoError(t, err)
	require.Len(t, values, 1)
	require.Equal(t, "user", values[0].UserID)
}

func TestGetAll_PolicyDenied(t *testing.T) {
	policy := newPolicy(t, false)
	store := newFakeSessionStore()
	store.setInfo(types.ExportInfo{
		ID:        "job#user#export#job",
		UserID:    "user",
		Resources: []string{"db1"},
	})

	s := &exportService{sessionStore: store, policy: policy}
	values, err := s.GetAll(policyCtx())
	require.NoError(t, err)
	require.Empty(t, values)
}

func TestGetAll_PolicyLegacyRecord(t *testing.T) {
	policy := newPolicy(t, true)
	store := newFakeSessionStore()
	store.setInfo(types.ExportInfo{
		ID:     "job#user#export#job",
		UserID: "user",
	})

	s := &exportService{sessionStore: store, policy: policy}
	values, err := s.GetAll(policyCtx())
	require.NoError(t, err)
	require.Empty(t, values)
}

func TestGetAll_PolicyFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		Return(nil, context.DeadlineExceeded)
	policy := accesspolicy.New(pdpClient, "database", "database")

	store := newFakeSessionStore()
	store.setInfo(types.ExportInfo{
		ID:        "job#user#export#job",
		UserID:    "user",
		Resources: []string{"db1"},
	})

	s := &exportService{sessionStore: store, policy: policy}
	values, err := s.GetAll(policyCtx())
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, values)
}

func TestGetAll_PolicyDisabled(t *testing.T) {
	store := newFakeSessionStore()
	store.setInfo(types.ExportInfo{
		ID:                  "job#user#export#job",
		UserID:              "user",
		Resources:           []string{"db1"},
		FileStorePathPrefix: "user/job",
	})
	store.setInfo(types.ExportInfo{
		ID:     "job#other#export#legacy",
		UserID: "other",
	})

	// A nil policy service means PDP is disabled in the config:
	// all records are returned regardless of owner and saved resources.
	s := &exportService{sessionStore: store, policy: nil, urlPrefix: "http://files"}
	values, err := s.GetAll(policyCtx())
	require.NoError(t, err)
	require.Len(t, values, 2)
}

func TestRestoreExport_Policy(t *testing.T) {
	t.Run("revoked resources", func(t *testing.T) {
		policy := newPolicy(t, false)
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:        "job#user#export#job",
			UserID:    "user",
			Status:    types.ExportStatusStart,
			Resources: []string{"db1"},
		})
		s := &exportService{sessionStore: store, policy: policy}

		err := s.RestoreExport(policyCtx(), "job#user#export#job")
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("legacy record", func(t *testing.T) {
		policy := newPolicy(t, true)
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:     "job#user#export#job",
			UserID: "user",
			Status: types.ExportStatusStart,
		})
		s := &exportService{sessionStore: store, policy: policy}

		err := s.RestoreExport(policyCtx(), "job#user#export#job")
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("legacy record is allowed when policy is disabled", func(t *testing.T) {
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:     "job#user#export#job",
			UserID: "user",
			Status: types.ExportStatusStart,
		})
		fileStore := &fakeFileStore{done: make(chan struct{})}
		// A nil policy service means PDP is disabled in the config.
		s := &exportService{
			sessionStore: store,
			fileStore:    fileStore,
			policy:       nil,
			partLength:   time.Hour,
			workersCount: 1,
			startCtx:     context.Background(),
		}

		err := s.RestoreExport(policyCtx(), "job#user#export#job")
		require.NoError(t, err)
		<-fileStore.done
	})
}

func TestCancelExport_Policy(t *testing.T) {
	policy := newPolicy(t, true)
	store := newFakeSessionStore()
	store.setInfo(types.ExportInfo{
		ID:     "job#other#export#job",
		UserID: "other",
		Status: types.ExportStatusStart,
	})
	s := &exportService{sessionStore: store, policy: policy}

	err := s.CancelExport(policyCtx(), "job#other#export#job")
	require.ErrorIs(t, err, types.ErrPermissionDenied)

	t.Run("other user is allowed when policy is disabled", func(t *testing.T) {
		store := newFakeSessionStore()
		store.setInfo(types.ExportInfo{
			ID:     "job#other#export#job",
			UserID: "other",
			Status: types.ExportStatusStart,
		})
		// A nil policy service means PDP is disabled in the config.
		s := &exportService{sessionStore: store, policy: nil}

		err := s.CancelExport(policyCtx(), "job#other#export#job")
		require.NoError(t, err)
	})
}

func policyCtx() context.Context {
	return types.SetUserKey(context.Background(), "user")
}

type fakeSessionStore struct {
	mu sync.Mutex

	infos    map[string]types.ExportInfo
	started  types.ExportInfo
	finished chan struct{}
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{finished: make(chan struct{})}
}

func (s *fakeSessionStore) startedCalled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started.ID != ""
}

func (s *fakeSessionStore) startedInfo() types.ExportInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started
}

func (s *fakeSessionStore) StartExport(_ context.Context, sessionID string, info types.ExportInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	info.ID = sessionID
	s.started = info

	checkInfo := info
	checkInfo.Status = types.ExportStatusCancel
	if s.infos == nil {
		s.infos = make(map[string]types.ExportInfo)
	}
	s.infos[sessionID] = checkInfo
	return nil
}

func (s *fakeSessionStore) CheckExport(_ context.Context, sessionID string) (types.ExportInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	info, ok := s.infos[sessionID]
	if !ok {
		return types.ExportInfo{}, types.ErrNotFound
	}
	return info, nil
}

func (s *fakeSessionStore) setInfo(info types.ExportInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.infos == nil {
		s.infos = make(map[string]types.ExportInfo)
	}
	s.infos[info.ID] = info
}

func (s *fakeSessionStore) CancelExport(context.Context, string) error       { return nil }
func (s *fakeSessionStore) FailExport(context.Context, string, string) error { return nil }

func (s *fakeSessionStore) FinishExport(context.Context, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	select {
	case <-s.finished:
	default:
		close(s.finished)
	}
	return nil
}

func (s *fakeSessionStore) ConfirmPart(context.Context, string, int, types.Size) error { return nil }
func (s *fakeSessionStore) GetCurActiveExport(context.Context) (string, error) {
	return "", sessionstore.ErrNoActiveExport
}
func (s *fakeSessionStore) Lock(context.Context, string) error { return nil }
func (s *fakeSessionStore) GetAllExports(context.Context) ([]types.ExportInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := make([]types.ExportInfo, 0, len(s.infos))
	for id := range s.infos {
		result = append(result, s.infos[id])
	}
	return result, nil
}

type fakeFileStore struct {
	done chan struct{}
	once sync.Once
}

func (s *fakeFileStore) PutObject(context.Context, string, io.Reader) error {
	s.once.Do(func() { close(s.done) })
	return nil
}

func newPolicy(t *testing.T, allowed bool) *accesspolicy.Service {
	t.Helper()
	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		AnyTimes().
		Return(&pdpapi.CheckAccessResponse{Allowed: allowed}, nil)
	return accesspolicy.New(pdpClient, "database", "database")
}
