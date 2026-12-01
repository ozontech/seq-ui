package asyncsearches

import (
	"context"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/cenkalti/backoff/v4"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"

	"github.com/ozontech/seq-ui/internal/api/httputil"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	"github.com/ozontech/seq-ui/internal/pkg/repository"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/internal/pkg/service/profiles"
	"github.com/ozontech/seq-ui/logger"
	"github.com/ozontech/seq-ui/metric"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

const (
	backoffInitialInterval = 250 * time.Millisecond
	maxBackoffElapsedTime  = 2 * time.Second

	deleteExpiredAsyncSearchesInterval = 1 * time.Minute
)

type Service interface {
	StartAsyncSearch(context.Context, *seqapi.StartAsyncSearchRequest) (*seqapi.StartAsyncSearchResponse, error)
	DeleteAsyncSearch(context.Context, *seqapi.DeleteAsyncSearchRequest) (*seqapi.DeleteAsyncSearchResponse, error)
	CancelAsyncSearch(context.Context, *seqapi.CancelAsyncSearchRequest) (*seqapi.CancelAsyncSearchResponse, error)
	FetchAsyncSearchResult(context.Context, *seqapi.FetchAsyncSearchResultRequest) (*seqapi.FetchAsyncSearchResultResponse, error)
	GetAsyncSearchesList(context.Context, *seqapi.GetAsyncSearchesListRequest) (*seqapi.GetAsyncSearchesListResponse, error)
	ExportAsyncSearch(context.Context, *seqapi.ExportAsyncSearchRequest, *httputil.ChunkedWriter) error
}

type service struct {
	repo  repository.AsyncSearches
	seqDB seqdb.Client

	policy *accesspolicy.Service
	cfg    *config.AsyncSearchOptions
	env    string
}

func New(
	ctx context.Context,
	cfg *config.AsyncSearch,
	repo repository.AsyncSearches,
	seqDBClients map[string]seqdb.Client,
	policy *accesspolicy.Service,
) map[string]Service {
	serviceByEnv := make(map[string]Service, max(1, len(cfg.Envs)))
	if len(cfg.Envs) > 0 {
		for envName, envOptions := range cfg.Envs {
			serviceByEnv[envName] = newService(ctx, repo, seqDBClients, policy, envOptions, envName)
		}
	} else {
		serviceByEnv[""] = newService(ctx, repo, seqDBClients, policy, &cfg.Options, "")
	}

	return serviceByEnv
}

func newService(
	ctx context.Context,
	repo repository.AsyncSearches,
	seqDBClients map[string]seqdb.Client,
	policy *accesspolicy.Service,
	cfg *config.AsyncSearchOptions,
	env string,
) Service {
	s := &service{
		repo:  repo,
		seqDB: seqDBClients[cfg.SeqDBID],

		policy: policy,
		cfg:    cfg,
		env:    env,
	}

	go s.deleteExpiredAsyncSearches(ctx)

	return s
}

func (s *service) StartAsyncSearch(ctx context.Context, req *seqapi.StartAsyncSearchRequest) (*seqapi.StartAsyncSearchResponse, error) {
	ownerID, err := profiles.GetIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if utf8.RuneCountInString(req.Query) > s.cfg.ListQueryLengthLimit {
		metric.AsyncSearchQueryTooLong.Inc()
	}

	effectiveQuery, resources, err := s.policy.AuthorizeQuery(ctx, req.GetQuery(), req.GetResources())
	if err != nil {
		return nil, err
	}

	if effectiveQuery != req.GetQuery() {
		req = proto.Clone(req).(*seqapi.StartAsyncSearchRequest)
		req.Query = effectiveQuery
	}

	resp, err := s.seqDB.StartAsyncSearch(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to start async search: %w", err)
	}

	// we can retry multiple times after the async search saved in seq-db
	err = backoff.Retry(func() error {
		return s.repo.SaveAsyncSearch(ctx, types.SaveAsyncSearchRequest{
			SearchID:  resp.SearchId,
			OwnerID:   ownerID,
			ExpiresAt: time.Now().Add(req.Retention.AsDuration()),
			Meta:      req.GetMeta(),
			Env:       s.env,
			Resources: resources,
		})
	}, backoff.NewExponentialBackOff(
		backoff.WithInitialInterval(backoffInitialInterval),
		backoff.WithMaxElapsedTime(maxBackoffElapsedTime),
	))
	if err != nil {
		return nil, fmt.Errorf("failed to save async search: %w", err)
	}

	return resp, nil
}

func (s *service) DeleteAsyncSearch(ctx context.Context, req *seqapi.DeleteAsyncSearchRequest) (*seqapi.DeleteAsyncSearchResponse, error) {
	ownerID, err := profiles.GetIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	searchInfo, err := s.repo.GetAsyncSearchById(ctx, types.GetAsyncSearchByIdRequest{
		SearchID: req.SearchId,
		Env:      s.env,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get async search by id: %w", err)
	}

	if searchInfo.OwnerID != ownerID && !s.isAdmin(ctx) {
		return nil, types.NewErrPermissionDenied("delete async search")
	}

	resp, err := s.seqDB.DeleteAsyncSearch(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to delete async search from seq-db: %w", err)
	}

	// we can retry multiple times after the async search is deleted from seq-db
	err = backoff.Retry(func() error {
		return s.repo.DeleteAsyncSearch(ctx, types.DeleteAsyncSearchRequest{
			SearchID: req.SearchId,
			Env:      s.env,
		})
	}, backoff.NewExponentialBackOff(
		backoff.WithInitialInterval(backoffInitialInterval),
		backoff.WithMaxElapsedTime(maxBackoffElapsedTime),
	))
	if err != nil {
		return nil, fmt.Errorf("failed to delete async search from db: %w", err)
	}

	return resp, nil
}

func (s *service) CancelAsyncSearch(ctx context.Context, req *seqapi.CancelAsyncSearchRequest) (*seqapi.CancelAsyncSearchResponse, error) {
	ownerID, err := profiles.GetIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	searchInfo, err := s.repo.GetAsyncSearchById(ctx, types.GetAsyncSearchByIdRequest{
		SearchID: req.SearchId,
		Env:      s.env,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get async search by id: %w", err)
	}

	if searchInfo.OwnerID != ownerID && !s.isAdmin(ctx) {
		return nil, types.NewErrPermissionDenied("cancel async search")
	}

	resp, err := s.seqDB.CancelAsyncSearch(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to cancel async search in seq-db: %w", err)
	}

	return resp, nil
}

func (s *service) FetchAsyncSearchResult(ctx context.Context, req *seqapi.FetchAsyncSearchResultRequest) (*seqapi.FetchAsyncSearchResultResponse, error) {
	searchInfo, err := s.repo.GetAsyncSearchById(ctx, types.GetAsyncSearchByIdRequest{
		SearchID: req.SearchId,
		Env:      s.env,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get async search by id: %w", err)
	}

	if err := s.policy.AuthorizeResources(ctx, searchInfo.Resources); err != nil {
		return nil, err
	}

	resp, err := s.seqDB.FetchAsyncSearchResult(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch search result: %w", err)
	}

	resp.Meta = searchInfo.Meta

	return resp, nil
}

func (s *service) ExportAsyncSearch(ctx context.Context, req *seqapi.ExportAsyncSearchRequest, cw *httputil.ChunkedWriter) error {
	searchInfo, err := s.repo.GetAsyncSearchById(ctx, types.GetAsyncSearchByIdRequest{
		SearchID: req.GetSearchId(),
		Env:      s.env,
	})
	if err != nil {
		return fmt.Errorf("failed to get async search by id: %w", err)
	}

	if err := s.policy.AuthorizeResources(ctx, searchInfo.Resources); err != nil {
		return err
	}

	if err := s.seqDB.ExportAsyncSearch(ctx, req, cw); err != nil {
		return fmt.Errorf("failed to export async search: %w", err)
	}
	return nil
}

func (s *service) GetAsyncSearchesList(ctx context.Context, req *seqapi.GetAsyncSearchesListRequest) (*seqapi.GetAsyncSearchesListResponse, error) {
	searches, err := s.repo.GetAsyncSearchesList(ctx, types.GetAsyncSearchesListRequest{
		Owner: req.OwnerName,
		Env:   s.env,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get async searches list from db: %w", err)
	}

	ownerNameByID := make(map[string]string, len(searches))
	searchIDs := make([]string, 0, len(searches))
	for i := range searches {
		search := &searches[i]
		ownerNameByID[search.SearchID] = search.OwnerName
		searchIDs = append(searchIDs, search.SearchID)
	}

	if len(searchIDs) == 0 {
		return &seqapi.GetAsyncSearchesListResponse{}, nil
	}

	resp, err := s.seqDB.GetAsyncSearchesList(ctx, req, searchIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get async searches list from seq-db: %w", err)
	}

	for _, as := range resp.Searches {
		as.OwnerName = ownerNameByID[as.SearchId]
		as.Request.Query = s.trimQueryToLimit(as.Request.Query, s.cfg.ListQueryLengthLimit)
	}

	return resp, nil
}

func (s *service) isAdmin(ctx context.Context) bool {
	userName, err := types.GetUserKey(ctx)
	if err != nil {
		return false
	}

	return slices.Index(s.cfg.AdminUsers, userName) >= 0
}

func (s *service) deleteExpiredAsyncSearches(ctx context.Context) {
	ticker := time.NewTicker(deleteExpiredAsyncSearchesInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := s.repo.DeleteExpiredAsyncSearches(ctx, types.DeleteExpiredAsyncSearchesRequest{
				Env: s.env,
			})
			if err != nil {
				logger.Error("DeleteExpiredAsyncSearches error", zap.Error(err))
			}
		}
	}
}

func (s *service) trimQueryToLimit(query string, limit int) string {
	count := 0
	for i := range query {
		if count == limit {
			return query[:i] + "..."
		}
		count++
	}
	return query
}
