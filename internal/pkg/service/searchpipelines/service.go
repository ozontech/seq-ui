package searchpipelines

import (
	"context"
	"fmt"

	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	"github.com/ozontech/seq-ui/internal/pkg/mask"
)

type Service interface {
	Execute(ctx context.Context, steps []Step, env string, window TimeRange) (*RunResult, error)
}

type service struct {
	envs map[string]*searchEnv
}

type searchEnv struct {
	client    seqdb.Client
	envLimits config.SeqAPILimits
	masker    *mask.Masker
}

func New(cfg config.SeqAPI, clients map[string]seqdb.Client) (Service, error) {
	if len(cfg.Envs) == 0 {
		cfg.Envs = map[string]*config.SeqAPIOptions{"": &cfg.Options}
		cfg.DefaultEnv = ""
	}
	envs := make(map[string]*searchEnv, len(cfg.Envs))
	for name, options := range cfg.Envs {
		if options == nil || clients[options.SeqDBID] == nil {
			return nil, fmt.Errorf("no seq-db client configured for env %q", name)
		}
		masker, err := mask.New(options.Masking)
		if err != nil {
			return nil, fmt.Errorf("masking for env %q: %w", name, err)
		}
		envs[name] = &searchEnv{
			client:    clients[options.SeqDBID],
			envLimits: options.Limits,
			masker:    masker,
		}
	}
	defaultEnv, ok := envs[cfg.DefaultEnv]
	if !ok {
		return nil, fmt.Errorf("default env %q is not configured", cfg.DefaultEnv)
	}
	envs[""] = defaultEnv
	return &service{envs: envs}, nil
}
