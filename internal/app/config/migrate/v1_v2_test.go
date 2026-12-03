package migrate

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "github.com/ozontech/seq-ui/internal/app/config/v1"
	v2 "github.com/ozontech/seq-ui/internal/app/config/v2"
)

func TestV1ToV2PDPDisabledOrMissing(t *testing.T) {
	cfg := V1ToV2(v1.Config{})
	require.Nil(t, cfg.Clients.PDP)

	// disabled PDP is not migrated
	cfg = V1ToV2(v1.Config{
		Clients: &v1.Clients{
			PDP: &v1.PDP{Addr: "pdp:9000"},
		},
	})
	require.Nil(t, cfg.Clients.PDP)
}

func TestV1ToV2PDPMigration(t *testing.T) {
	cfg := V1ToV2(v1.Config{
		Clients: &v1.Clients{
			PDP: &v1.PDP{
				Enabled:       true,
				Addr:          "logging-platform-bridge:9000",
				Timeout:       5 * time.Second,
				ObjectType:    "database",
				ResourceField: "database",
				CacheTTL:      time.Minute,
			},
		},
	})

	require.NotNil(t, cfg.Clients.PDP)
	pdp := cfg.Clients.PDP
	require.True(t, pdp.Enabled)
	require.Equal(t, "logging-platform-bridge:9000", pdp.Addr)
	require.Equal(t, 5*time.Second, pdp.Timeout)
	require.Equal(t, "database", pdp.ObjectType)
	require.Equal(t, "database", pdp.ResourceField)

	// v1 has no cache ids, the default inmemory cache is used
	require.NotNil(t, pdp.Cache)
	require.Equal(t, v2.DefaultInmemID, pdp.Cache.ID)
	require.Equal(t, time.Minute, pdp.Cache.TTL)
}

func TestV1ToV2PDPMigrationWithRedis(t *testing.T) {
	cfg := V1ToV2(v1.Config{
		Server: &v1.Server{
			Cache: v1.Cache{Redis: &v1.Redis{Addr: "redis:6379"}},
		},
		Clients: &v1.Clients{
			PDP: &v1.PDP{
				Enabled:  true,
				Addr:     "pdp:9000",
				CacheTTL: 15 * time.Second,
			},
		},
	})

	require.NotNil(t, cfg.Clients.PDP)
	require.NotNil(t, cfg.Clients.PDP.Cache)
	require.Equal(t, v2.DefaultRedisWithInmemID, cfg.Clients.PDP.Cache.ID)
	require.Equal(t, 15*time.Second, cfg.Clients.PDP.Cache.TTL)
}

func TestV1ToV2PDPMigrationDefaultsAreAppliedByValidation(t *testing.T) {
	// empty object_type/resource_field/timeout are migrated as is;
	// defaults are applied by v2 validate
	cfg := V1ToV2(v1.Config{
		Clients: &v1.Clients{
			PDP: &v1.PDP{Enabled: true, Addr: "pdp:9000"},
		},
	})

	require.NotNil(t, cfg.Clients.PDP)
	require.Equal(t, "", cfg.Clients.PDP.ObjectType)
	require.Equal(t, "", cfg.Clients.PDP.ResourceField)
	require.Equal(t, time.Duration(0), cfg.Clients.PDP.Timeout)
	require.Nil(t, cfg.Clients.PDP.Cache)
}
