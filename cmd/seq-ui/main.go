package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"go.uber.org/zap"

	"github.com/ozontech/seq-ui/buildinfo"
	"github.com/ozontech/seq-ui/internal/api"
	admin_v1 "github.com/ozontech/seq-ui/internal/api/admin/v1"
	dashboards_v1 "github.com/ozontech/seq-ui/internal/api/dashboards/v1"
	errorgroups_v1 "github.com/ozontech/seq-ui/internal/api/errorgroups/v1"
	massexport_v1 "github.com/ozontech/seq-ui/internal/api/massexport/v1"
	seqapi_v1 "github.com/ozontech/seq-ui/internal/api/seqapi/v1"
	userprofile_v1 "github.com/ozontech/seq-ui/internal/api/userprofile/v1"
	"github.com/ozontech/seq-ui/internal/app/config/loader"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/app/config/watcher"
	"github.com/ozontech/seq-ui/internal/app/server"
	"github.com/ozontech/seq-ui/internal/pkg/cache"
	"github.com/ozontech/seq-ui/internal/pkg/client/pdp"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	"github.com/ozontech/seq-ui/internal/pkg/repository"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/internal/pkg/service/admin"
	"github.com/ozontech/seq-ui/internal/pkg/service/dashboards"
	"github.com/ozontech/seq-ui/internal/pkg/service/errorgroups"
	"github.com/ozontech/seq-ui/internal/pkg/service/massexport"
	"github.com/ozontech/seq-ui/internal/pkg/service/profiles"
	"github.com/ozontech/seq-ui/internal/pkg/service/userprofile"
	"github.com/ozontech/seq-ui/logger"
	"github.com/ozontech/seq-ui/tracing"
)

const defaultConfig = "config/config.example.yaml"

func main() {
	// Load .env file for local development (optional).
	// OS environment variables take precedence.
	_ = godotenv.Load()

	f := parseFlags()

	logger.Info("hi, I am seq-ui",
		zap.String("version", buildinfo.Version),
		zap.String("build_time", buildinfo.BuildTime),
	)

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	run(ctx, f)
}

type flags struct {
	configs          []string
	watchCfg         *bool
	watchCfgInterval *time.Duration
}

func parseFlags() *flags {
	var f flags

	flag.Func("config", "application config, repeat the flag to merge several configs of the same version", func(path string) error {
		f.configs = append(f.configs, path)
		return nil
	})
	f.watchCfg = flag.Bool("watch-config", false, "check for changes in config files and perform auto reload (disabled by default)")
	f.watchCfgInterval = flag.Duration("watch-config-interval", time.Minute, "config watcher interval (1m by default)")

	flag.Parse()

	return &f
}

func run(ctx context.Context, f *flags) {
	if len(f.configs) == 0 {
		logger.Warn("app uses the default config file, to provide your own config use -config flag")
		f.configs = append(f.configs, defaultConfig)
	}

	var err error
	if err = tracing.Init(); err != nil {
		logger.Error("failed to init tracing", zap.Error(err))
	}

	var (
		cfg        *config.Config
		cfgWatcher *watcher.ConfigWatcher
	)
	if *f.watchCfg {
		cfgWatcher, err = watcher.NewConfigWatcher(f.configs, *f.watchCfgInterval)
		if err != nil {
			logger.Fatal("failed to init config watcher", zap.Error(err))
		}
		cfg = cfgWatcher.Config()
	} else {
		cfg, err = loader.FromFiles(f.configs)
		if err != nil {
			logger.Fatal("failed to load config", zap.Error(err))
		}
	}

	registrar := initApp(ctx, cfg, cfgWatcher)

	serv, err := server.New(ctx, cfg, registrar)
	if err != nil {
		logger.Fatal("failed to init servers", zap.Error(err))
	}

	if cfgWatcher != nil {
		cfgWatcher.AddOnChange(func(cfg *config.Config) {
			logger.Info("start reloading server")

			serv.Reload(cfg)
		})

		go cfgWatcher.Run(ctx)
	}

	// Run launches configured grpc/http servers and debug server. On successful
	// shutdown http.ErrServerClosed is returned because of http.Server.Serve.
	if err = serv.Run(ctx); !errors.Is(err, http.ErrServerClosed) {
		logger.Fatal("failed to run servers", zap.Error(err))
	}
}

func initApp(ctx context.Context, cfg *config.Config, cfgWatcher *watcher.ConfigWatcher) *api.Registrar {
	logger.Info("initializing caches")
	if err := cache.Init(ctx, &cfg.Cache); err != nil {
		logger.Fatal("failed to init caches", zap.Error(err))
	}

	logger.Info("initializing seq-db clients")
	seqDBClients, err := initSeqDBClients(ctx, cfg)
	if err != nil {
		logger.Fatal("failed to init seq-db clients", zap.Error(err))
	}

	policySvc, err := initPolicySvc(ctx, cfg)
	if err != nil {
		logger.Fatal("failed to init access policy", zap.Error(err))
	}

	apiSeqDBClients := wrapSeqDBClients(seqDBClients, policySvc)

	logger.Info("initializing clickhouse clients")
	chClients, err := initClickHouseClients(ctx, cfg)
	if err != nil {
		logger.Fatal("failed to init clickhouse clients", zap.Error(err))
	}

	logger.Info("initializing db")
	db, err := initDb(ctx, cfg.DB)
	if err != nil {
		logger.Fatal("failed to init db", zap.Error(err))
	}

	var massExportV1 *massexport_v1.MassExport
	if cfg.Handlers.MassExport != nil {
		logger.Info("initializing mass export")
		massExportSvc, err := massexport.New(ctx, cfg.Handlers.MassExport, seqDBClients, policySvc)
		if err != nil {
			logger.Fatal("failed to init mass export", zap.Error(err))
		}
		massExportV1 = massexport_v1.New(massExportSvc)
	}

	var (
		adminV1       *admin_v1.Admin
		userProfileV1 *userprofile_v1.UserProfile
		dashboardsV1  *dashboards_v1.Dashboards
		asyncRepo     repository.AsyncSearches
	)
	if db != nil {
		repo := repository.New(db, cfg.DB.RequestTimeout)
		userProfilesSvc := userprofile.New(repo.UserProfiles, repo.FavoriteQueries)
		dashboardsSvc := dashboards.New(repo.Dashboards)
		profiles.Init(repo.UserProfiles.GetOrCreate)

		logger.Info("initializing user profile")
		userProfileV1 = userprofile_v1.New(userProfilesSvc)
		logger.Info("initializing dashboards")
		dashboardsV1 = dashboards_v1.New(dashboardsSvc)

		asyncRepo = repo.AsyncSearches

		if cfg.Handlers.Admin != nil {
			logger.Info("initializing admin")
			adminSvc := admin.New(cfg.Handlers.Admin, repo.Admin, repo.UserProfiles)
			adminV1 = admin_v1.New(adminSvc)
		}
	}

	logger.Info("initializing seqapi")
	seqApiV1 := seqapi_v1.New(ctx, &cfg.Handlers.SeqAPI, apiSeqDBClients, asyncRepo, policySvc)

	var errorGroupsV1 *errorgroups_v1.ErrorGroups
	if cfg.Handlers.ErrorGroups != nil {
		logger.Info("initializing error groups")
		errorGroupsSvc := errorgroups.New(cfg.Handlers.ErrorGroups, &cfg.Clients, chClients)
		errorGroupsV1 = errorgroups_v1.New(errorGroupsSvc)
	}

	if cfgWatcher != nil {
		cfgWatcher.AddOnChange(func(cfg *config.Config) {
			logger.Info("start reloading access policy")

			reloadedPolicySvc, err := initPolicySvc(ctx, cfg)
			if err != nil {
				// keep the previous access policy, it is safer than running without one
				logger.Error("failed to reload access policy", zap.Error(err))
				reloadedPolicySvc = policySvc
			}
			policySvc = reloadedPolicySvc

			logger.Info("start reloading seq-db clients")

			seqDBClients, err := initSeqDBClients(ctx, cfg)
			if err != nil {
				logger.Error("failed to reload seq-db clients", zap.Error(err))
				return
			}

			seqApiV1.Reload(ctx, &cfg.Handlers.SeqAPI, wrapSeqDBClients(seqDBClients, policySvc), policySvc)

			if massExportV1 != nil && cfg.Handlers.MassExport != nil {
				svcs, err := massexport.New(ctx, cfg.Handlers.MassExport, seqDBClients, policySvc)
				if err != nil {
					logger.Error("failed to reload mass export", zap.Error(err))
					return
				}
				massExportV1.Reload(svcs)
			}
		})
	}

	return api.NewRegistrar(adminV1, seqApiV1, userProfileV1, dashboardsV1, massExportV1, errorGroupsV1)
}

func initPolicySvc(ctx context.Context, cfg *config.Config) (*accesspolicy.Service, error) {
	pdpClient, err := initPDPClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if pdpClient == nil {
		return nil, nil
	}

	logger.Info("pdp authorization is enabled")

	return accesspolicy.New(
		pdpClient,
		cfg.Clients.PDP.ObjectType,
		cfg.Clients.PDP.ResourceField,
	), nil
}

// wrapSeqDBClients returns policy-aware clients for the synchronous Seq API.
// Clients without PDP authorization are returned as is.
func wrapSeqDBClients(clients map[string]seqdb.Client, policySvc *accesspolicy.Service) map[string]seqdb.Client {
	if policySvc == nil {
		return clients
	}

	wrapped := make(map[string]seqdb.Client, len(clients))
	for id, client := range clients {
		wrapped[id] = seqdb.NewPolicyClient(client, policySvc)
	}
	return wrapped
}

func initSeqDBClients(ctx context.Context, cfg *config.Config) (map[string]seqdb.Client, error) {
	clients := make(map[string]seqdb.Client, len(cfg.Clients.SeqDB))
	for id, clientCfg := range cfg.Clients.SeqDB {
		client, err := createSeqDBClient(ctx, id, clientCfg, &cfg.Handlers.SeqAPI)
		if err != nil {
			return nil, fmt.Errorf("failed to create seq-db client %q: %w", id, err)
		}
		clients[id] = client
	}

	return clients, nil
}

func createSeqDBClient(ctx context.Context, id string, cfg *config.SeqDBClient, seqAPI *config.SeqAPI) (seqdb.Client, error) {
	var maxSearchLimit int32
	if len(seqAPI.Envs) == 0 && seqAPI.Options.SeqDBID == id {
		maxSearchLimit = seqAPI.Options.Limits.MaxSearchLimit
	}

	// one seqdb client can be used by several envs, so it must accept the largest one
	for _, env := range seqAPI.Envs {
		if env.SeqDBID == id {
			maxSearchLimit = max(maxSearchLimit, env.Limits.MaxSearchLimit)
		}
	}

	clientParams := seqdb.ClientParams{
		Addrs:          cfg.Addrs,
		Timeout:        cfg.Timeout,
		MaxRetries:     cfg.RequestRetries,
		MaxRecvMsgSize: cfg.AvgDocSize * 1024 * int(maxSearchLimit),
	}
	if cfg.RequestRetriesBackoff != nil {
		clientParams.InitialRetryBackoff = cfg.RequestRetriesBackoff.InitialInterval
		clientParams.MaxRetryBackoff = cfg.RequestRetriesBackoff.MaxInterval
	}
	if cfg.GRPCParams != nil && cfg.GRPCParams.Keepalive != nil {
		clientParams.GRPCKeepaliveParams = &seqdb.GRPCKeepaliveParams{
			Time:                cfg.GRPCParams.Keepalive.Time,
			Timeout:             cfg.GRPCParams.Keepalive.Timeout,
			PermitWithoutStream: cfg.GRPCParams.Keepalive.PermitWithoutStream,
		}
	}

	return seqdb.NewGRPCClient(ctx, clientParams)
}

func initPDPClient(ctx context.Context, cfg *config.Config) (pdp.Client, error) {
	pdpCfg := cfg.Clients.PDP
	if pdpCfg == nil || !pdpCfg.Enabled {
		return nil, nil
	}

	var client pdp.Client
	client, err := pdp.NewGRPCClient(ctx, pdp.Params{
		Addr:    pdpCfg.Addr,
		Timeout: pdpCfg.Timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create pdp client: %w", err)
	}

	if pdpCfg.Cache != nil {
		cacheImpl, ok := cache.ByID(pdpCfg.Cache.ID)
		if !ok {
			return nil, fmt.Errorf("pdp cache %q not found", pdpCfg.Cache.ID)
		}
		client = pdp.NewCachedClient(client, cacheImpl, pdpCfg.Cache.TTL)
	}

	return client, nil
}

func initDb(ctx context.Context, cfg *config.DB) (*pgxpool.Pool, error) {
	if cfg == nil {
		logger.Warn("db config is nil, running without db")
		return nil, nil
	}
	pgxCfg, err := pgxpool.ParseConfig(cfg.ConnString())
	if err != nil {
		return nil, fmt.Errorf("failed to parse connection string: %w", err)
	}
	if !*cfg.UsePreparedStatements {
		// By default, pgx uses the QueryExecModeCacheStatement and automatically prepares and caches prepared statements.
		// However, this may be incompatible with proxies such as PGBouncer.
		pgxCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
		logger.Info("db running without prepared statements")
	}

	pool, err := pgxpool.NewWithConfig(ctx, pgxCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create pgx pool: %w", err)
	}

	return pool, nil
}

func initClickHouseClients(ctx context.Context, cfg *config.Config) (map[string]driver.Conn, error) {
	clients := make(map[string]driver.Conn, len(cfg.Clients.ClickHouse))
	for id, clientCfg := range cfg.Clients.ClickHouse {
		client, err := createClickHouseClient(ctx, clientCfg)
		if err != nil {
			return nil, fmt.Errorf("failed to create clickhouse client %q: %w", id, err)
		}
		clients[id] = client
	}

	return clients, nil
}

func createClickHouseClient(ctx context.Context, cfg *config.CHClient) (driver.Conn, error) {
	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr: cfg.Addrs,
		Auth: clickhouse.Auth{
			Database: cfg.Database,
			Username: cfg.Username,
			Password: cfg.Password,
		},
		DialTimeout: cfg.DialTimeout,
		ReadTimeout: cfg.ReadTimeout,
	})
	if err != nil {
		return nil, err
	}

	if err := conn.Ping(ctx); err != nil {
		return nil, err
	}

	return conn, nil
}
