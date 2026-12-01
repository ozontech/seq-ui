package massexport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/internal/pkg/client/seqdb"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/internal/pkg/service/massexport/filestore"
	"github.com/ozontech/seq-ui/internal/pkg/service/massexport/sessionstore"
	"github.com/ozontech/seq-ui/logger"
)

type Service interface {
	StartExport(ctx context.Context, req types.StartExportRequest) (types.StartExportResponse, error)
	CheckExport(ctx context.Context, sessionID string) (types.ExportInfo, error)
	CancelExport(ctx context.Context, sessionID string) error
	RestoreExport(ctx context.Context, sessionID string) error
	GetAll(ctx context.Context) ([]types.ExportInfo, error)
}

type exportService struct {
	sessionStore sessionstore.SessionStore

	fileStore filestore.FileStore

	downloader *seqProxyDownloader

	policy *accesspolicy.Service

	batchSize    uint64
	workersCount int

	partLength time.Duration
	urlPrefix  string

	tasksChannelSize int

	startCtx context.Context

	authEnabled  bool
	allowedUsers []string
}

const (
	defaultBatchSize        = uint64(10000)
	defaultTasksChannelSize = int(1e6)
	defaultPartLength       = 1 * time.Hour
)

func New(
	ctx context.Context,
	cfg *config.MassExport,
	seqDBClients map[string]seqdb.Client,
	policy *accesspolicy.Service,
) (map[string]Service, error) {
	serviceByEnv := make(map[string]Service, max(1, len(cfg.Envs)))
	if len(cfg.Envs) > 0 {
		for envName, envOptions := range cfg.Envs {
			svc, err := newService(ctx, envOptions, seqDBClients, policy, envName)
			if err != nil {
				return nil, fmt.Errorf("env %q: %w", envName, err)
			}
			serviceByEnv[envName] = svc
		}
	} else {
		svc, err := newService(ctx, &cfg.Options, seqDBClients, policy, "")
		if err != nil {
			return nil, err
		}
		serviceByEnv[""] = svc
	}

	return serviceByEnv, nil
}

func newService(
	ctx context.Context,
	cfg *config.MassExportOptions,
	seqDBClients map[string]seqdb.Client,
	policy *accesspolicy.Service,
	env string,
) (Service, error) {
	sessionStore, err := sessionstore.NewCacheSessionStore(ctx, &cfg.SessionStore, env)
	if err != nil {
		return nil, fmt.Errorf("init session store: %w", err)
	}
	logger.Info("session store initialized")

	fileStore, err := filestore.NewS3(ctx, cfg.FileStore.S3)
	if err != nil {
		return nil, fmt.Errorf("init file store: %w", err)
	}
	logger.Info("file store initialized")

	batchSize := defaultBatchSize
	if cfg.DownloadParams.BatchSize > 0 {
		batchSize = cfg.DownloadParams.BatchSize
	}

	if cfg.WorkersCount <= 0 {
		return nil, errors.New("no export workers")
	}

	partLength := defaultPartLength
	if cfg.PartLength > 0 {
		err = checkPartLength(cfg.PartLength)
		if err != nil {
			return nil, fmt.Errorf("check part length: %w", err)
		}

		partLength = cfg.PartLength
	}

	authEnabled := len(cfg.AllowedUsers) > 0
	if !authEnabled {
		logger.Warn("mass exports allowed for all users")
	}

	if cfg.URLPrefix == "" {
		return nil, fmt.Errorf("empty URL prefix")
	}

	tasksChannelSize := defaultTasksChannelSize
	if cfg.TasksChannelSize != 0 {
		if cfg.TasksChannelSize < 0 {
			return nil, fmt.Errorf("negative parts channel capacity: %d", cfg.TasksChannelSize)
		}
		tasksChannelSize = cfg.TasksChannelSize
	}

	downloader := newSeqProxyDownloader(seqDBClients[cfg.SeqDBID], cfg.DownloadParams)

	return &exportService{
		sessionStore: sessionStore,

		fileStore: fileStore,

		downloader: downloader,

		policy: policy,

		batchSize:    batchSize,
		workersCount: cfg.WorkersCount,

		partLength: partLength,
		urlPrefix:  cfg.URLPrefix,

		startCtx: ctx,

		tasksChannelSize: tasksChannelSize,

		authEnabled:  authEnabled,
		allowedUsers: cfg.AllowedUsers,
	}, nil
}

func (s *exportService) StartExport(ctx context.Context, req types.StartExportRequest) (types.StartExportResponse, error) {
	userName, err := s.auth(ctx)
	if err != nil {
		return types.StartExportResponse{}, err
	}

	from := floor(req.From, s.partLength)
	to := ceil(req.To, s.partLength)

	curTime := time.Now().UnixMilli()
	jobID := fmt.Sprintf("%s_%d", req.Name, curTime)
	sessionID := fmt.Sprintf("job#%s#export#%s", userName, jobID)
	fileStorePathPrefix := fmt.Sprintf("%s/%s", userName, jobID)

	partsCount := int(to.Sub(from) / s.partLength)

	effectiveQuery, resources, err := s.policy.AuthorizeQuery(ctx, req.Query, req.Resources)
	if err != nil {
		return types.StartExportResponse{}, err
	}

	err = s.sessionStore.StartExport(ctx, sessionID, types.ExportInfo{
		ID:     sessionID,
		UserID: userName,

		Status: types.ExportStatusStart,

		CreatedAt: time.Now(),
		StartedAt: time.Now(),

		PartIsUploaded: make([]bool, partsCount),

		FileStorePathPrefix: fileStorePathPrefix,

		From:       from,
		To:         to,
		Query:      effectiveQuery,
		Resources:  resources,
		BatchSize:  s.batchSize,
		PartLength: s.partLength,
	})

	if err != nil {
		return types.StartExportResponse{}, fmt.Errorf("start export: %w", err)
	}

	go s.exportAllParts(s.startCtx, sessionID)

	return types.StartExportResponse{
		SessionID: sessionID,
	}, nil
}

func (s *exportService) CheckExport(ctx context.Context, sessionID string) (types.ExportInfo, error) {
	userName, err := s.auth(ctx)
	if err != nil {
		return types.ExportInfo{}, err
	}

	info, err := s.sessionStore.CheckExport(ctx, sessionID)
	if err != nil {
		return types.ExportInfo{}, err
	}

	if s.policy.Enabled() && info.UserID != userName {
		return types.ExportInfo{}, types.NewErrPermissionDenied("check export")
	}
	if err := s.policy.AuthorizeResources(ctx, info.Resources); err != nil {
		return types.ExportInfo{}, err
	}

	s.setLinks(&info)

	return info, nil
}

func (s *exportService) CancelExport(ctx context.Context, sessionID string) error {
	userName, err := s.auth(ctx)
	if err != nil {
		return err
	}

	info, err := s.sessionStore.CheckExport(ctx, sessionID)
	if err != nil {
		return err
	}
	if s.policy.Enabled() && info.UserID != userName {
		return types.NewErrPermissionDenied("cancel export")
	}

	return s.sessionStore.CancelExport(ctx, sessionID)
}

func (s *exportService) RestoreExport(ctx context.Context, sessionID string) error {
	userName, err := s.auth(ctx)
	if err != nil {
		return err
	}

	info, err := s.sessionStore.CheckExport(ctx, sessionID)
	if err != nil {
		return err
	}
	if s.policy.Enabled() && info.UserID != userName {
		return types.NewErrPermissionDenied("restore export")
	}
	if err := s.policy.AuthorizeResources(ctx, info.Resources); err != nil {
		return err
	}

	if info.Status != types.ExportStatusStart {
		return fmt.Errorf(
			"export '%s' must have status '%s' but actual status is '%s'",
			sessionID, types.ExportStatusStart, info.Status,
		)
	}

	curActiveExport, err := s.sessionStore.GetCurActiveExport(ctx)
	if err == nil {
		return fmt.Errorf("has active export: %s", curActiveExport)
	}

	if !errors.Is(err, sessionstore.ErrNoActiveExport) {
		return fmt.Errorf("get current active export: %w", err)
	}

	err = s.sessionStore.Lock(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}

	go s.exportAllParts(s.startCtx, sessionID)
	return nil
}

func (s *exportService) GetAll(ctx context.Context) ([]types.ExportInfo, error) {
	userName, err := s.auth(ctx)
	if err != nil {
		return nil, err
	}

	values, err := s.sessionStore.GetAllExports(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]types.ExportInfo, 0, len(values))
	for i := range values {
		if s.policy.Enabled() {
			if values[i].UserID != userName {
				continue
			}
			if err := s.policy.AuthorizeResources(ctx, values[i].Resources); err != nil {
				if errors.Is(err, types.ErrPermissionDenied) {
					continue
				}
				return nil, fmt.Errorf("authorize resources for export %q: %w", values[i].ID, err)
			}
		}
		s.setLinks(&values[i])
		result = append(result, values[i])
	}

	return result, nil
}

func (s *exportService) auth(ctx context.Context) (string, error) {
	user, err := types.GetUserKey(ctx)
	if err != nil {
		if !s.policy.Enabled() && !s.authEnabled {
			return "anonymous", nil
		}
		return "", err
	}

	if s.authEnabled && slices.Index(s.allowedUsers, user) == -1 {
		return "", fmt.Errorf("%w: user '%s' not allowed", types.ErrPermissionDenied, user)
	}

	return user, nil
}

func (s *exportService) getFileLink(fileStorePath string) string {
	return fmt.Sprintf("%s/%s", s.urlPrefix, fileStorePath)
}

func getLinksPath(fileStorePathPrefix string) string {
	return fmt.Sprintf("%s/links", fileStorePathPrefix)
}

func (s *exportService) setLinks(info *types.ExportInfo) {
	linksPath := getLinksPath(info.FileStorePathPrefix)
	info.Links = s.getFileLink(linksPath)
}
