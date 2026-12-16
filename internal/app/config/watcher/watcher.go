package watcher

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.uber.org/zap"

	"github.com/ozontech/seq-ui/internal/app/config/loader"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/logger"
	"github.com/ozontech/seq-ui/metric"
)

const (
	minInterval = 10 * time.Second

	errTypeRead  = "read"
	errTypeParse = "parse"
)

type ConfigWatcher struct {
	paths    []string
	interval time.Duration

	current     atomic.Value // current config
	currentHash uint64       // current config hash

	onChange []func(*config.Config) // onChange hooks
}

func NewConfigWatcher(paths []string, interval time.Duration, onChange ...func(*config.Config)) (*ConfigWatcher, error) {
	w := &ConfigWatcher{
		paths:    paths,
		interval: max(interval, minInterval),
		onChange: onChange,
	}

	raw, err := loader.FromFilesRaw(w.paths)
	if err != nil {
		return nil, err
	}

	w.currentHash = xxhash.Sum64(raw)

	cfg, err := loader.Parse(raw)
	if err != nil {
		return nil, err
	}

	w.current.Store(cfg)

	return w, nil
}

func (w *ConfigWatcher) Config() *config.Config {
	return w.current.Load().(*config.Config)
}

func (w *ConfigWatcher) AddOnChange(fn func(*config.Config)) {
	w.onChange = append(w.onChange, fn)
}

func (w *ConfigWatcher) Run(ctx context.Context) {
	logger.Info("start config watcher", zap.Duration("interval", w.interval))

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			w.reload()
		case <-ctx.Done():
			return
		}
	}
}

func (w *ConfigWatcher) reload() {
	logger.Info("start config watcher reload")

	logErr := func(err error, errType string) {
		logger.Error(fmt.Sprintf("watcher failed to %s configs", errType), zap.Error(err))
		metric.ConfigWatcherError.WithLabelValues(errType).Inc()
	}

	raw, err := loader.FromFilesRaw(w.paths)
	if err != nil {
		logErr(err, errTypeRead)
		return
	}

	hash := xxhash.Sum64(raw)
	if w.currentHash == hash {
		logger.Info("config is the same, skip reloading")
		return
	}

	cfg, err := loader.Parse(raw)
	if err != nil {
		logErr(err, errTypeParse)
		return
	}

	w.current.Store(cfg)
	w.currentHash = hash
	logger.Info("config watcher has successfully reload the config")

	for _, hook := range w.onChange {
		hook(cfg)
	}
}
