package grpc

import (
	"sync"

	"github.com/ozontech/seq-ui/internal/pkg/service/massexport"
	api "github.com/ozontech/seq-ui/pkg/massexport/v1"
)

type API struct {
	api.UnimplementedMassExportServiceServer

	serviceByEnv map[string]massexport.Service
	mu           sync.RWMutex
}

func New(serviceByEnv map[string]massexport.Service) *API {
	return &API{
		serviceByEnv: serviceByEnv,
	}
}

func (a *API) Reload(serviceByEnv map[string]massexport.Service) {
	a.mu.Lock()
	a.serviceByEnv = serviceByEnv
	a.mu.Unlock()
}

func (a *API) getSvc(env string) massexport.Service {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.serviceByEnv[env]
}
