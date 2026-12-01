package pdp

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"

	"github.com/ozontech/seq-ui/internal/pkg/cache"
	mock_cache "github.com/ozontech/seq-ui/internal/pkg/cache/mock"
	"github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
)

type fakeUnderlying struct {
	checkAccessCalls           int
	listAccessibleObjectsCalls int

	checkAccess func(username, objectType, objectName string) (*pdpapi.CheckAccessResponse, error)
	list        func(username, objectType string) (*pdpapi.ListAccessibleObjectsResponse, error)
}

func (f *fakeUnderlying) CheckAccess(
	_ context.Context, username, objectType, objectName string,
) (*pdpapi.CheckAccessResponse, error) {
	f.checkAccessCalls++
	if f.checkAccess != nil {
		return f.checkAccess(username, objectType, objectName)
	}
	return &pdpapi.CheckAccessResponse{Allowed: false}, nil
}

func (f *fakeUnderlying) ListAccessibleObjects(
	_ context.Context, username, objectType string,
) (*pdpapi.ListAccessibleObjectsResponse, error) {
	f.listAccessibleObjectsCalls++
	if f.list != nil {
		return f.list(username, objectType)
	}
	return &pdpapi.ListAccessibleObjectsResponse{}, nil
}

func allowedScopeResp() *pdpapi.CheckAccessResponse {
	return &pdpapi.CheckAccessResponse{
		Allowed: true,
		Scope: &pdpapi.AccessScope{
			Predicates: []*pdpapi.Predicate{{
				Conditions: []*pdpapi.ScopeCondition{{Field: "database", Value: "payments"}},
			}},
		},
	}
}

func mustMarshal(t *testing.T, resp proto.Message) string {
	t.Helper()

	value, err := proto.Marshal(resp)
	require.NoError(t, err)
	return string(value)
}

func newCached(t *testing.T) (*CachedClient, *fakeUnderlying, *mock_cache.MockCache) {
	t.Helper()

	ctrl := gomock.NewController(t)
	underlying := &fakeUnderlying{}
	mockCache := mock_cache.NewMockCache(ctrl)
	client := NewCachedClient(underlying, mockCache, time.Minute)
	return client, underlying, mockCache
}

func TestCachedClient_CheckAccessAllowedCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	resp := allowedScopeResp()
	underlying.checkAccess = func(string, string, string) (*pdpapi.CheckAccessResponse, error) {
		return resp, nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), mustMarshal(t, resp), time.Minute)

	got, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)

	// cache hit: no extra RPC
	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return(mustMarshal(t, resp), nil)

	got, err = client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessDeniedCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	resp := &pdpapi.CheckAccessResponse{Allowed: false}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), mustMarshal(t, resp), time.Minute)

	got, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.False(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessUnrestrictedScopeCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	resp := &pdpapi.CheckAccessResponse{
		Allowed: true,
		Scope:   &pdpapi.AccessScope{},
	}
	underlying.checkAccess = func(string, string, string) (*pdpapi.CheckAccessResponse, error) {
		return resp, nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), mustMarshal(t, resp), time.Minute)

	got, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return(mustMarshal(t, resp), nil)

	got, err = client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessNilScopeNotCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	underlying.checkAccess = func(string, string, string) (*pdpapi.CheckAccessResponse, error) {
		return &pdpapi.CheckAccessResponse{Allowed: true}, nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	// no SetWithTTL expected

	got, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessTransportErrorNotCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	underlying.checkAccess = func(string, string, string) (*pdpapi.CheckAccessResponse, error) {
		return nil, context.DeadlineExceeded
	}

	_, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.Error(t, err)
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessCorruptedPayloadMiss(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	underlying.checkAccess = func(string, string, string) (*pdpapi.CheckAccessResponse, error) {
		return allowedScopeResp(), nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("not-a-proto", nil)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), mustMarshal(t, allowedScopeResp()), time.Minute)

	got, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessCacheReadErrorIsMiss(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	underlying.checkAccess = func(string, string, string) (*pdpapi.CheckAccessResponse, error) {
		return allowedScopeResp(), nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", context.DeadlineExceeded)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), mustMarshal(t, allowedScopeResp()), time.Minute)

	got, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessCacheWriteErrorDoesNotAffectDecision(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	underlying.checkAccess = func(string, string, string) (*pdpapi.CheckAccessResponse, error) {
		return allowedScopeResp(), nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(context.DeadlineExceeded)

	got, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	require.True(t, got.GetAllowed())
	require.Equal(t, 1, underlying.checkAccessCalls)
}

func TestCachedClient_CheckAccessKeysIsolation(t *testing.T) {
	client, _, mockCache := newCached(t)

	keys := make(map[string]struct{})
	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, key string) { keys[key] = struct{}{} }).
		Return("", cache.ErrNotFound).
		Times(4)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, key string, _ string, _ time.Duration) { keys[key] = struct{}{} }).
		Times(4)

	_, err := client.CheckAccess(context.Background(), "john", "database", "payments")
	require.NoError(t, err)
	_, err = client.CheckAccess(context.Background(), "jane", "database", "payments")
	require.NoError(t, err)
	_, err = client.CheckAccess(context.Background(), "john", "dashboard", "payments")
	require.NoError(t, err)
	_, err = client.CheckAccess(context.Background(), "john", "database", "search")
	require.NoError(t, err)

	// 4 calls must produce 4 distinct keys (read and write use the same key)
	require.Len(t, keys, 4)
}

func TestCachedClient_ListCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	resp := &pdpapi.ListAccessibleObjectsResponse{
		Objects: []*pdpapi.AccessibleObject{{
			Name: "payments",
			Scope: &pdpapi.AccessScope{
				Predicates: []*pdpapi.Predicate{{
					Conditions: []*pdpapi.ScopeCondition{{Field: "database", Value: "payments"}},
				}},
			},
		}},
	}
	underlying.list = func(string, string) (*pdpapi.ListAccessibleObjectsResponse, error) {
		return resp, nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), mustMarshal(t, resp), time.Minute)

	got, err := client.ListAccessibleObjects(context.Background(), "john", "database")
	require.NoError(t, err)
	require.Len(t, got.GetObjects(), 1)
	require.Equal(t, 1, underlying.listAccessibleObjectsCalls)

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return(mustMarshal(t, resp), nil)

	got, err = client.ListAccessibleObjects(context.Background(), "john", "database")
	require.NoError(t, err)
	require.Len(t, got.GetObjects(), 1)
	require.Equal(t, 1, underlying.listAccessibleObjectsCalls)
}

func TestCachedClient_ListEmptyCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)
	resp := &pdpapi.ListAccessibleObjectsResponse{}
	underlying.list = func(string, string) (*pdpapi.ListAccessibleObjectsResponse, error) {
		return resp, nil
	}

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	mockCache.EXPECT().SetWithTTL(gomock.Any(), gomock.Any(), mustMarshal(t, resp), time.Minute)

	got, err := client.ListAccessibleObjects(context.Background(), "john", "database")
	require.NoError(t, err)
	require.Empty(t, got.GetObjects())
	require.Equal(t, 1, underlying.listAccessibleObjectsCalls)

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return(mustMarshal(t, resp), nil)

	got, err = client.ListAccessibleObjects(context.Background(), "john", "database")
	require.NoError(t, err)
	require.Empty(t, got.GetObjects())
	require.Equal(t, 1, underlying.listAccessibleObjectsCalls)
}

func TestCachedClient_ListTransportErrorNotCached(t *testing.T) {
	client, underlying, mockCache := newCached(t)

	mockCache.EXPECT().Get(gomock.Any(), gomock.Any()).Return("", cache.ErrNotFound)
	underlying.list = func(string, string) (*pdpapi.ListAccessibleObjectsResponse, error) {
		return nil, context.DeadlineExceeded
	}

	_, err := client.ListAccessibleObjects(context.Background(), "john", "database")
	require.Error(t, err)
	require.Equal(t, 1, underlying.listAccessibleObjectsCalls)
}
