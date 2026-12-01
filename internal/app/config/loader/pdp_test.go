package loader

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeTempConfig(t *testing.T, content string) []string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return []string{path}
}

func TestFromFilesPDPV2Enabled(t *testing.T) {
	paths := writeTempConfig(t, `
version: 2
server:
  http:
    addr: ":5555"
  auth:
    options:
      jwt:
        secret_key: "secret"
clients:
  seq_db:
    default:
      addrs: ["seq-db-proxy:9004"]
      timeout: 15s
  pdp:
    enabled: true
    addr: "logging-platform-bridge:9000"
handlers:
  seq_api:
    options:
      seq_db_id: default
`)

	cfg, err := FromFiles(paths)
	require.NoError(t, err)

	require.NotNil(t, cfg.Clients.PDP)
	require.True(t, cfg.Clients.PDP.Enabled)
	require.Equal(t, "logging-platform-bridge:9000", cfg.Clients.PDP.Addr)
	require.Equal(t, "database", cfg.Clients.PDP.ObjectType)
	require.Equal(t, "database", cfg.Clients.PDP.ResourceField)
	require.Equal(t, "5s", cfg.Clients.PDP.Timeout.String())
}

func TestFromFilesPDPV2EnabledWithoutAddr(t *testing.T) {
	paths := writeTempConfig(t, `
version: 2
server:
  http:
    addr: ":5555"
  auth:
    options:
      jwt:
        secret_key: "secret"
clients:
  seq_db:
    default:
      addrs: ["seq-db-proxy:9004"]
      timeout: 15s
  pdp:
    enabled: true
handlers:
  seq_api:
    options:
      seq_db_id: default
`)

	_, err := FromFiles(paths)
	require.Error(t, err)
	require.Contains(t, err.Error(), "clients.pdp.addr cannot be empty")
}

func TestFromFilesPDPV2EnabledWithoutAuth(t *testing.T) {
	paths := writeTempConfig(t, `
version: 2
server:
  http:
    addr: ":5555"
clients:
  seq_db:
    default:
      addrs: ["seq-db-proxy:9004"]
      timeout: 15s
  pdp:
    enabled: true
    addr: "pdp:9000"
handlers:
  seq_api:
    options:
      seq_db_id: default
`)

	_, err := FromFiles(paths)
	require.Error(t, err)
	require.Contains(t, err.Error(), "server.auth must be configured")
}

func TestFromFilesPDPV2StrictUnknownField(t *testing.T) {
	paths := writeTempConfig(t, `
version: 2
server:
  http:
    addr: ":5555"
clients:
  seq_db:
    default:
      addrs: ["seq-db-proxy:9004"]
      timeout: 15s
  pdp:
    enabled: false
    unknown_field: 1
handlers:
  seq_api:
    options:
      seq_db_id: default
`)

	_, err := FromFiles(paths)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown_field")
}

func TestFromFilesPDPCache(t *testing.T) {
	paths := writeTempConfig(t, `
version: 2
server:
  http:
    addr: ":5555"
  auth:
    options:
      jwt:
        secret_key: "secret"
cache:
  inmemory:
    pdp:
clients:
  seq_db:
    default:
      addrs: ["seq-db-proxy:9004"]
      timeout: 15s
  pdp:
    enabled: true
    addr: "pdp:9000"
    cache:
      id: pdp
      ttl: 30s
handlers:
  seq_api:
    options:
      seq_db_id: default
`)

	cfg, err := FromFiles(paths)
	require.NoError(t, err)

	require.NotNil(t, cfg.Clients.PDP.Cache)
	require.Equal(t, "pdp", cfg.Clients.PDP.Cache.ID)
	require.Equal(t, "30s", cfg.Clients.PDP.Cache.TTL.String())
}

func TestFromFilesPDPCacheUnknownID(t *testing.T) {
	paths := writeTempConfig(t, `
version: 2
server:
  http:
    addr: ":5555"
  auth:
    options:
      jwt:
        secret_key: "secret"
clients:
  seq_db:
    default:
      addrs: ["seq-db-proxy:9004"]
      timeout: 15s
  pdp:
    enabled: true
    addr: "pdp:9000"
    cache:
      id: nonexistent
      ttl: 30s
handlers:
  seq_api:
    options:
      seq_db_id: default
`)

	_, err := FromFiles(paths)
	require.Error(t, err)
	require.Contains(t, err.Error(), `clients.pdp.cache.id "nonexistent" not found in cache`)
}

func TestFromFilesPDPV1Migration(t *testing.T) {
	paths := writeTempConfig(t, `
server:
  http_addr: ":5555"
  jwt_secret_key: "secret"
clients:
  seq_db_addrs: ["seq-db-proxy:9004"]
  seq_db_timeout: 15s
  pdp:
    enabled: true
    addr: "logging-platform-bridge:9000"
    timeout: 5s
    object_type: database
    resource_field: database
    cache_ttl: 30s
handlers:
  seq_api:
    max_search_limit: 100
`)

	cfg, err := FromFiles(paths)
	require.NoError(t, err)

	require.NotNil(t, cfg.Clients.PDP)
	require.True(t, cfg.Clients.PDP.Enabled)
	require.Equal(t, "logging-platform-bridge:9000", cfg.Clients.PDP.Addr)
	require.Equal(t, "database", cfg.Clients.PDP.ObjectType)
	require.Equal(t, "database", cfg.Clients.PDP.ResourceField)
	require.NotNil(t, cfg.Clients.PDP.Cache)
	require.Equal(t, "default_inmem", cfg.Clients.PDP.Cache.ID)
	require.Equal(t, "30s", cfg.Clients.PDP.Cache.TTL.String())
}

func TestFromFilesPDPV2Disabled(t *testing.T) {
	paths := writeTempConfig(t, `
version: 2
server:
  http:
    addr: ":5555"
clients:
  seq_db:
    default:
      addrs: ["seq-db-proxy:9004"]
      timeout: 15s
  pdp:
    enabled: false
handlers:
  seq_api:
    options:
      seq_db_id: default
`)

	cfg, err := FromFiles(paths)
	require.NoError(t, err)
	require.NotNil(t, cfg.Clients.PDP)
	require.False(t, cfg.Clients.PDP.Enabled)
}
