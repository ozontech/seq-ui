package pdp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"

	"github.com/ozontech/seq-ui/internal/pkg/cache"
	"github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	"github.com/ozontech/seq-ui/logger"
)

const cacheKeyVersion = "v1"

// CachedClient caches valid PDP responses.
// Transport errors, corrupted payloads and malformed responses are never
// cached: a cache read error is treated as a miss followed by a PDP RPC,
// a cache write error is logged and does not change the decision.
type CachedClient struct {
	underlying Client
	cache      cache.Cache
	ttl        time.Duration
}

func NewCachedClient(underlying Client, cacheImpl cache.Cache, ttl time.Duration) *CachedClient {
	return &CachedClient{
		underlying: underlying,
		cache:      cacheImpl,
		ttl:        ttl,
	}
}

func (c *CachedClient) CheckAccess(
	ctx context.Context,
	username, objectType, objectName string,
) (*pdpapi.CheckAccessResponse, error) {
	key := checkAccessCacheKey(objectType, username, objectName)

	if raw, err := c.cache.Get(ctx, key); err == nil {
		var resp pdpapi.CheckAccessResponse
		if unmarshalErr := proto.Unmarshal([]byte(raw), &resp); unmarshalErr == nil {
			return &resp, nil
		} else {
			logger.Warn("pdp: corrupted cached check_access response", zap.Error(unmarshalErr))
		}
	}

	resp, err := c.underlying.CheckAccess(ctx, username, objectType, objectName)
	if err != nil {
		return nil, err
	}

	if checkAccessCacheable(resp) {
		c.set(ctx, key, resp)
	}

	return resp, nil
}

func (c *CachedClient) ListAccessibleObjects(
	ctx context.Context,
	username, objectType string,
) (*pdpapi.ListAccessibleObjectsResponse, error) {
	key := listAccessibleObjectsCacheKey(objectType, username)

	if raw, err := c.cache.Get(ctx, key); err == nil {
		var resp pdpapi.ListAccessibleObjectsResponse
		if unmarshalErr := proto.Unmarshal([]byte(raw), &resp); unmarshalErr == nil {
			return &resp, nil
		} else {
			logger.Error("pdp: corrupted cached list_accessible_objects", zap.Error(unmarshalErr))
		}
	}

	resp, err := c.underlying.ListAccessibleObjects(ctx, username, objectType)
	if err != nil {
		return nil, err
	}

	if listCacheable(resp) {
		c.set(ctx, key, resp)
	}

	return resp, nil
}

func (c *CachedClient) set(ctx context.Context, key string, resp proto.Message) {
	value, err := proto.Marshal(resp)
	if err != nil {
		logger.Error("pdp: failed to marshal cached response", zap.Error(err))
		return
	}

	if err := c.cache.SetWithTTL(ctx, key, string(value), c.ttl); err != nil {
		logger.Error("pdp: failed to store response in cache", zap.Error(err))
	}
}

func checkAccessCacheKey(objectType, username, objectName string) string {
	return fmt.Sprintf("%s:check_access:%s:%s:%s", cacheKeyVersion, objectType, hash(username), hash(objectName))
}

func listAccessibleObjectsCacheKey(objectType, username string) string {
	return fmt.Sprintf("%s:list_accessible_objects:%s:%s", cacheKeyVersion, objectType, hash(username))
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func checkAccessCacheable(resp *pdpapi.CheckAccessResponse) bool {
	if !resp.GetAllowed() {
		return true
	}
	return hasValidScope(resp.GetScope())
}

func listCacheable(resp *pdpapi.ListAccessibleObjectsResponse) bool {
	// An empty list is a valid negative response.
	for _, obj := range resp.GetObjects() {
		if !hasValidScope(obj.GetScope()) {
			return false
		}
	}
	return true
}

func hasValidScope(scope *pdpapi.AccessScope) bool {
	if scope == nil {
		return false
	}
	for _, predicate := range scope.GetPredicates() {
		if len(predicate.GetConditions()) == 0 {
			return false
		}
	}
	return true
}
