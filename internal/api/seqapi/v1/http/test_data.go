package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/common"
	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/test"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	asyncsearches "github.com/ozontech/seq-ui/internal/pkg/service/async_searches"
)

// Shared test data.
var (
	errSomethingWrong = errors.New("something happened wrong")
	testSearchID      = "69e4a4a6-0922-43bd-952d-060a86c2b622"
	testQuery         = "message:error"
	testTimestamp     = time.Date(2023, time.September, 25, 10, 20, 30, 0, time.UTC)
)

func setupTestAPI(data test.APITestData) *API {
	seqDBClients := make(map[string]seqdb.Client, max(1, len(data.Cfg.Envs)))
	asyncSearhesByEnv := make(map[string]asyncsearches.Service, max(1, len(data.Cfg.Envs)))

	if len(data.Cfg.Envs) == 0 {
		seqDBClients[data.Cfg.Options.SeqDBID] = data.Mocks.SeqDB
		asyncSearhesByEnv[""] = data.Mocks.AsyncSearchesSvc
	}
	for envName, envOptions := range data.Cfg.Envs {
		seqDBClients[envOptions.SeqDBID] = data.Mocks.SeqDB
		asyncSearhesByEnv[envName] = data.Mocks.AsyncSearchesSvc
	}

	if data.Mocks.AsyncSearchesSvc == nil {
		asyncSearhesByEnv = nil
	}

	api := New(context.Background(), &data.Cfg, seqDBClients, nil, nil)

	for env, svc := range asyncSearhesByEnv {
		params := api.paramsByEnv[env]
		params.asyncSvc = svc
		api.paramsByEnv[env] = params
	}

	if data.Mocks.Cache != nil {
		caches := data.Cfg.Options.Caches
		for env, params := range api.paramsByEnv {
			if caches.Events != nil {
				params.caches.Events = &common.HandlerCache{Cache: data.Mocks.Cache, KeyPrefix: "seqapi_event_", TTL: caches.Events.TTL}
			}
			if caches.Fields != nil {
				params.caches.Fields = &common.HandlerCache{Cache: data.Mocks.Cache, KeyPrefix: "seqapi_fields", TTL: caches.Fields.TTL}
			}
			if caches.LogsLifespan != nil {
				params.caches.LogsLifespan = &common.HandlerCache{Cache: data.Mocks.Cache, KeyPrefix: "seqapi_logs_lifespan", TTL: caches.LogsLifespan.TTL}
			}
			api.paramsByEnv[env] = params
		}
	}

	return api
}

func withQueryParamID(h http.HandlerFunc, id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rCtx := chi.NewRouteContext()
		rCtx.URLParams.Add("id", id)
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rCtx))
		h(w, r)
	}
}
