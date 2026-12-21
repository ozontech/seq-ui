package http

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/common"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/app/tokenlimiter"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	"github.com/ozontech/seq-ui/internal/pkg/mask"
	"github.com/ozontech/seq-ui/internal/pkg/repository"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	asyncsearches "github.com/ozontech/seq-ui/internal/pkg/service/async_searches"
	"github.com/ozontech/seq-ui/logger"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

type apiParams struct {
	client        seqdb.Client
	options       *config.SeqAPIOptions
	masker        *mask.Masker
	pinnedFields  fields
	systemFields  fields
	exportLimiter *tokenlimiter.Limiter
	caches        common.HandlerCaches

	asyncSvc    asyncsearches.Service
	asyncCancel context.CancelFunc

	policySvc *accesspolicy.Service
}

type API struct {
	config    *config.SeqAPI
	asyncRepo repository.AsyncSearches
	policySvc *accesspolicy.Service

	paramsByEnv  map[string]*apiParams
	envsResponse getEnvsResponse
	mu           sync.RWMutex

	nowFn func() time.Time // for testing
}

func New(ctx context.Context, cfg *config.SeqAPI, clients map[string]seqdb.Client, asyncRepo repository.AsyncSearches,
	policySvc *accesspolicy.Service,
) *API {
	paramsByEnv := make(map[string]*apiParams, max(1, len(cfg.Envs)))
	if len(cfg.Envs) > 0 {
		for envName, envOptions := range cfg.Envs {
			paramsByEnv[envName] = newAPIParams(ctx, envName, clients, envOptions, asyncRepo, policySvc)
		}
	} else {
		paramsByEnv[""] = newAPIParams(ctx, "", clients, &cfg.Options, asyncRepo, policySvc)
	}

	return &API{
		config:       cfg,
		paramsByEnv:  paramsByEnv,
		asyncRepo:    asyncRepo,
		policySvc:    policySvc,
		nowFn:        time.Now,
		envsResponse: parseEnvs(cfg),
	}
}

func newAPIParams(
	ctx context.Context,
	env string,
	clients map[string]seqdb.Client,
	options *config.SeqAPIOptions,
	asyncRepo repository.AsyncSearches,
	policySvc *accesspolicy.Service,
) *apiParams {
	client := clients[options.SeqDBID]

	masker, err := mask.New(options.Masking)
	if err != nil {
		logger.Fatal("failed to init masking", zap.String("env", env), zap.Error(err))
	}

	// for export
	if masker != nil {
		client.WithMasking(masker)
	}

	var (
		asyncSvc    asyncsearches.Service
		asyncCancel context.CancelFunc
	)
	if options.AsyncSearch != nil && asyncRepo != nil {
		ctx, asyncCancel = context.WithCancel(ctx)
		asyncSvc = asyncsearches.New(ctx, options.AsyncSearch, asyncRepo, client, env, policySvc)
	}

	return &apiParams{
		client:        client,
		options:       options,
		masker:        masker,
		pinnedFields:  parseFields(options.PinnedFields),
		systemFields:  parseFields(options.SystemFields),
		exportLimiter: tokenlimiter.New(options.Limits.MaxParallelExportRequests),
		caches:        common.NewHandlerCaches(env, options.Caches),

		asyncSvc:    asyncSvc,
		asyncCancel: asyncCancel,

		policySvc: policySvc,
	}
}

func (a *API) Router() chi.Router {
	mux := chi.NewMux()

	// seqapi
	mux.Post("/aggregation", a.serveGetAggregation)
	mux.Post("/aggregation_ts", a.serveGetAggregationTs)
	mux.Get("/events/{id}", a.serveGetEvent)
	mux.Post("/export", a.serveExport)
	mux.Get("/fields", a.serveGetFields)
	mux.Get("/fields/pinned", a.serveGetPinnedFields)
	mux.Post("/histogram", a.serveGetHistogram)
	mux.Get("/limits", a.serveGetLimits)
	mux.Post("/search", a.serveSearch)
	mux.Get("/status", a.serveStatus)
	mux.Get("/logs_lifespan", a.serveGetLogsLifespan)
	mux.Get("/envs", a.serveGetEnvs)
	mux.Get("/accessible_objects", a.serveGetAccessibleObjects)

	// async searches
	mux.Route("/async_search", func(r chi.Router) {
		r.Post("/start", a.serveStartAsyncSearch)
		r.Post("/fetch", a.serveFetchAsyncSearchResult)
		r.Post("/list", a.serveGetAsyncSearchesList)
		r.Post("/{id}/cancel", a.serveCancelAsyncSearch)
		r.Delete("/{id}", a.serveDeleteAsyncSearch)
		r.Post("/export", a.serveExportAsyncSearch)
	})

	return mux
}

func (a *API) Reload(
	ctx context.Context,
	cfg *config.SeqAPI,
	clients map[string]seqdb.Client,
	policySvc *accesspolicy.Service,
) {
	a.mu.Lock()
	defer a.mu.Unlock()

	// stop current async workers
	for _, p := range a.paramsByEnv {
		if p.asyncCancel != nil {
			p.asyncCancel()
		}
	}

	paramsByEnv := make(map[string]*apiParams, max(1, len(cfg.Envs)))
	if len(cfg.Envs) > 0 {
		for envName, envOptions := range cfg.Envs {
			paramsByEnv[envName] = newAPIParams(ctx, envName, clients, envOptions, a.asyncRepo, policySvc)
		}
	} else {
		paramsByEnv[""] = newAPIParams(ctx, "", clients, &cfg.Options, a.asyncRepo, policySvc)
	}

	a.config = cfg
	a.paramsByEnv = paramsByEnv
	a.envsResponse = parseEnvs(cfg)
	a.policySvc = policySvc
}

// getPolicySvc returns the policy service for env-independent handlers.
func (a *API) getPolicySvc() *accesspolicy.Service {
	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.policySvc
}

func (a *API) getParams(env string) *apiParams {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.paramsByEnv[env]
}

func parseFields(fields []config.Field) []field {
	res := make([]field, len(fields))
	for i, f := range fields {
		res[i] = field{
			Name: f.Name,
			Type: f.Type,
		}
	}
	return res
}

func parseEnvs(cfg *config.SeqAPI) getEnvsResponse {
	if len(cfg.Envs) == 0 {
		return getEnvsResponse{
			Envs: []envInfo{createEnvInfo("", &cfg.Options)},
		}
	}

	// sort environment names to ensure deterministic output
	names := slices.Collect(maps.Keys(cfg.Envs))
	common.SortEnvs(names)

	envs := make([]envInfo, 0, len(names))
	for _, name := range names {
		envs = append(envs, createEnvInfo(name, cfg.Envs[name]))
	}

	return getEnvsResponse{Envs: envs}
}

type apiErrorCode string //	@name	seqapi.v1.ErrorCode

const (
	aecNo                  apiErrorCode = "ERROR_CODE_NO"
	aecUnspecified         apiErrorCode = "ERROR_CODE_UNSPECIFIED"
	aecPartialResponse     apiErrorCode = "ERROR_CODE_PARTIAL_RESPONSE"
	aecQueryTooHeavy       apiErrorCode = "ERROR_CODE_QUERY_TOO_HEAVY"
	aecTooManyFractionsHit apiErrorCode = "ERROR_CODE_TOO_MANY_FRACTIONS_HIT"
)

func apiErrorCodeFromProto(proto seqapi.ErrorCode) apiErrorCode {
	switch proto {
	case seqapi.ErrorCode_ERROR_CODE_UNSPECIFIED:
		return aecUnspecified
	case seqapi.ErrorCode_ERROR_CODE_PARTIAL_RESPONSE:
		return aecPartialResponse
	case seqapi.ErrorCode_ERROR_CODE_QUERY_TOO_HEAVY:
		return aecQueryTooHeavy
	case seqapi.ErrorCode_ERROR_CODE_TOO_MANY_FRACTIONS_HIT:
		return aecTooManyFractionsHit
	default:
		return aecNo
	}
}

type apiError struct {
	Code    apiErrorCode `json:"code" default:"ERROR_CODE_NO"`
	Message string       `json:"message,omitempty"`
} //	@name	seqapi.v1.Error

func apiErrorFromProto(proto *seqapi.Error) apiError {
	return apiError{
		Code:    apiErrorCodeFromProto(proto.GetCode()),
		Message: proto.GetMessage(),
	}
}

type asyncSearchStatus string //	@name	seqapi.v1.AsyncSearchStatus

const (
	AsyncSearchStatusInProgress asyncSearchStatus = "in_progress"
	AsyncSearchStatusDone       asyncSearchStatus = "done"
	AsyncSearchStatusCanceled   asyncSearchStatus = "canceled"
	AsyncSearchStatusError      asyncSearchStatus = "error"
)

func asyncSearchStatusToProto(s asyncSearchStatus) (seqapi.AsyncSearchStatus, error) {
	switch s {
	case AsyncSearchStatusInProgress:
		return seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_IN_PROGRESS, nil
	case AsyncSearchStatusDone:
		return seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_DONE, nil
	case AsyncSearchStatusError:
		return seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_ERROR, nil
	case AsyncSearchStatusCanceled:
		return seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_CANCELED, nil
	default:
		return seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_UNSPECIFIED, types.NewErrInvalidRequestField("unknown async search status")
	}
}

func asyncSearchStatusFromProto(proto seqapi.AsyncSearchStatus) asyncSearchStatus {
	switch proto {
	case seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_DONE:
		return AsyncSearchStatusDone
	case seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_IN_PROGRESS:
		return AsyncSearchStatusInProgress
	case seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_ERROR:
		return AsyncSearchStatusError
	case seqapi.AsyncSearchStatus_ASYNC_SEARCH_STATUS_CANCELED:
		return AsyncSearchStatusCanceled
	default:
		return AsyncSearchStatusInProgress
	}
}

func createEnvInfo(envName string, opts *config.SeqAPIOptions) envInfo {
	return envInfo{
		Env:                       envName,
		MaxSearchLimit:            uint32(opts.Limits.MaxSearchLimit),
		MaxExportLimit:            uint32(opts.Limits.MaxExportLimit),
		MaxParallelExportRequests: uint32(opts.Limits.MaxParallelExportRequests),
		MaxAggregationsPerRequest: uint32(opts.Limits.MaxAggregationsPerRequest),
		SeqCliMaxSearchLimit:      uint32(opts.Limits.SeqCLIMaxSearchLimit),
	}
}
