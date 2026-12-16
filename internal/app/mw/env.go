package mw

import (
	"fmt"
	"sync"

	"github.com/ozontech/seq-ui/internal/app/config/v2"
)

// handlerEnvs describes envs of the handler.
type handlerEnvs struct {
	DefaultEnv string
	Envs       map[string]struct{}
}

// EnvResolver resolves env of the request for auth and rate limiting by api name.
// APIs not present in the resolver (userprofile, dashboards) or handlers without envs
// always use root options (empty env), env from the request is ignored for them.
type EnvResolver struct {
	envsByAPI map[string]handlerEnvs
	mu        sync.RWMutex
}

// NewEnvResolver collects envs of handlers that support envs.
func NewEnvResolver(handlers *config.Handlers) *EnvResolver {
	r := &EnvResolver{
		envsByAPI: make(map[string]handlerEnvs),
	}
	r.Reload(handlers)
	return r
}

func (r *EnvResolver) Reload(handlers *config.Handlers) {
	r.mu.Lock()
	defer r.mu.Unlock()

	clear(r.envsByAPI)

	seqAPIEnvs := handlerEnvs{DefaultEnv: handlers.SeqAPI.DefaultEnv, Envs: envNames(handlers.SeqAPI.Envs)}
	r.envsByAPI[seqApiAPI], r.envsByAPI[seqApiService] = seqAPIEnvs, seqAPIEnvs

	if h := handlers.ErrorGroups; h != nil {
		envs := handlerEnvs{DefaultEnv: h.DefaultEnv, Envs: envNames(h.Envs)}
		r.envsByAPI[errorGroupsAPI], r.envsByAPI[errorGroupsService] = envs, envs
	}
	if h := handlers.MassExport; h != nil {
		envs := handlerEnvs{DefaultEnv: h.DefaultEnv, Envs: envNames(h.Envs)}
		r.envsByAPI[massExportAPI], r.envsByAPI[massExportService] = envs, envs
	}
	if h := handlers.Admin; h != nil {
		envs := handlerEnvs{DefaultEnv: h.DefaultEnv, Envs: envNames(h.Envs)}
		r.envsByAPI[adminAPI], r.envsByAPI[adminService] = envs, envs
	}
}

func (r *EnvResolver) resolve(api, env string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	handler, ok := r.envsByAPI[api]
	if !ok || len(handler.Envs) == 0 {
		return "", nil
	}

	if env == "" {
		return handler.DefaultEnv, nil
	}

	if _, ok := handler.Envs[env]; !ok {
		return "", fmt.Errorf("env %q not found", env)
	}

	return env, nil
}

func envNames[T any](envs map[string]T) map[string]struct{} {
	names := make(map[string]struct{}, len(envs))
	for name := range envs {
		names[name] = struct{}{}
	}
	return names
}
