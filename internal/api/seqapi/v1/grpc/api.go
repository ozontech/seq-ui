package grpc

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/common"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	"github.com/ozontech/seq-ui/internal/pkg/mask"
	"github.com/ozontech/seq-ui/internal/pkg/repository"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	asyncsearches "github.com/ozontech/seq-ui/internal/pkg/service/async_searches"
	"github.com/ozontech/seq-ui/logger"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

type apiParams struct {
	client       seqdb.Client
	options      *config.SeqAPIOptions
	masker       *mask.Masker
	pinnedFields []*seqapi.Field
	systemFields []*seqapi.Field
	caches       common.HandlerCaches

	asyncSvc    asyncsearches.Service
	asyncCancel context.CancelFunc

	policySvc *accesspolicy.Service
}

type API struct {
	seqapi.UnimplementedSeqAPIServiceServer

	config    *config.SeqAPI
	asyncRepo repository.AsyncSearches
	policySvc *accesspolicy.Service

	paramsByEnv  map[string]*apiParams
	envsResponse *seqapi.GetEnvsResponse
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
	masker, err := mask.New(options.Masking)
	if err != nil {
		logger.Fatal("failed to init masking", zap.String("env", env), zap.Error(err))
	}

	client := clients[options.SeqDBID]

	var (
		asyncSvc    asyncsearches.Service
		asyncCancel context.CancelFunc
	)
	if options.AsyncSearch != nil && asyncRepo != nil {
		ctx, asyncCancel = context.WithCancel(ctx)
		asyncSvc = asyncsearches.New(ctx, options.AsyncSearch, asyncRepo, client, env, policySvc)
	}

	return &apiParams{
		client:       client,
		options:      options,
		masker:       masker,
		pinnedFields: parseFields(options.PinnedFields),
		systemFields: parseFields(options.SystemFields),
		caches:       common.NewHandlerCaches(env, options.Caches),

		asyncSvc:    asyncSvc,
		asyncCancel: asyncCancel,

		policySvc: policySvc,
	}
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

func parseFields(fields []config.Field) []*seqapi.Field {
	res := make([]*seqapi.Field, len(fields))
	for i, f := range fields {
		res[i] = &seqapi.Field{
			Name: f.Name,
			Type: seqdb.FieldTypeToProto(f.Type),
		}
	}
	return res
}

func parseEnvs(cfg *config.SeqAPI) *seqapi.GetEnvsResponse {
	if len(cfg.Envs) == 0 {
		return &seqapi.GetEnvsResponse{
			Envs: []*seqapi.GetEnvsResponse_Env{createEnvInfo("", &cfg.Options)},
		}
	}

	// sort environment names to ensure deterministic output
	names := slices.Collect(maps.Keys(cfg.Envs))
	common.SortEnvs(names)

	envs := make([]*seqapi.GetEnvsResponse_Env, 0, len(cfg.Envs))
	for _, name := range names {
		envs = append(envs, createEnvInfo(name, cfg.Envs[name]))
	}

	return &seqapi.GetEnvsResponse{Envs: envs}
}

func createEnvInfo(envName string, opts *config.SeqAPIOptions) *seqapi.GetEnvsResponse_Env {
	return &seqapi.GetEnvsResponse_Env{
		Env:                       envName,
		MaxSearchLimit:            uint32(opts.Limits.MaxSearchLimit),
		MaxExportLimit:            uint32(opts.Limits.MaxExportLimit),
		MaxParallelExportRequests: uint32(opts.Limits.MaxParallelExportRequests),
		MaxAggregationsPerRequest: uint32(opts.Limits.MaxAggregationsPerRequest),
		SeqCliMaxSearchLimit:      uint32(opts.Limits.SeqCLIMaxSearchLimit),
	}
}
