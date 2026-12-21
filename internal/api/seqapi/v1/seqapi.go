package seqapi_v1

import (
	"context"

	"github.com/go-chi/chi/v5"

	grpc_api "github.com/ozontech/seq-ui/internal/api/seqapi/v1/grpc"
	http_api "github.com/ozontech/seq-ui/internal/api/seqapi/v1/http"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	"github.com/ozontech/seq-ui/internal/pkg/repository"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
)

type SeqAPI struct {
	grpcAPI *grpc_api.API
	httpAPI *http_api.API
}

func New(
	ctx context.Context,
	cfg *config.SeqAPI,
	seqDBClients map[string]seqdb.Client,
	asyncRepo repository.AsyncSearches,
	policySvc *accesspolicy.Service,
) *SeqAPI {
	return &SeqAPI{
		grpcAPI: grpc_api.New(ctx, cfg, seqDBClients, asyncRepo, policySvc),
		httpAPI: http_api.New(ctx, cfg, seqDBClients, asyncRepo, policySvc),
	}
}

func (s *SeqAPI) GRPCServer() *grpc_api.API {
	return s.grpcAPI
}

func (s *SeqAPI) HTTPRouter() chi.Router {
	return s.httpAPI.Router()
}

func (s *SeqAPI) Reload(
	ctx context.Context,
	cfg *config.SeqAPI,
	clients map[string]seqdb.Client,
	policySvc *accesspolicy.Service,
) {
	s.grpcAPI.Reload(ctx, cfg, clients, policySvc)
	s.httpAPI.Reload(ctx, cfg, clients, policySvc)
}
