package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestValidatePDPDisabledOrMissing(t *testing.T) {
	cacheIDs := map[string]struct{}{"inmem": {}}

	require.NoError(t, validatePDP(nil, cacheIDs, &Auth{Options: AuthOptions{JWT: &JWT{}}}))
	require.NoError(t, validatePDP(&PDPClient{Enabled: false, Addr: "pdp:9000"}, cacheIDs, nil))
}

func TestValidatePDPDefaults(t *testing.T) {
	cacheIDs := map[string]struct{}{"inmem": {}}
	pdp := &PDPClient{
		Enabled: true,
		Addr:    "pdp:9000",
		Cache:   &HandlerCache{ID: "inmem"},
	}
	auth := &Auth{Options: AuthOptions{JWT: &JWT{SecretKey: "secret"}}}

	require.NoError(t, validatePDP(pdp, cacheIDs, auth))
	require.Equal(t, defaultPDPTimeout, pdp.Timeout)
	require.Equal(t, defaultPDPObjectType, pdp.ObjectType)
	require.Equal(t, defaultPDPResourceField, pdp.ResourceField)
	require.Equal(t, defaultPDPCacheTTL, pdp.Cache.TTL)
}

func TestValidatePDPNoAddr(t *testing.T) {
	cacheIDs := map[string]struct{}{}
	auth := &Auth{Options: AuthOptions{JWT: &JWT{}}}

	err := validatePDP(&PDPClient{Enabled: true}, cacheIDs, auth)
	require.EqualError(t, err, "clients.pdp.addr cannot be empty when pdp is enabled")
}

func TestValidatePDPNoAuth(t *testing.T) {
	cacheIDs := map[string]struct{}{}

	err := validatePDP(&PDPClient{Enabled: true, Addr: "pdp:9000"}, cacheIDs, nil)
	require.Equal(t, "clients.pdp: server.auth must be configured when pdp is enabled", err.Error())

	err = validatePDP(&PDPClient{Enabled: true, Addr: "pdp:9000"}, cacheIDs, &Auth{})
	require.Equal(t, "clients.pdp: server.auth must be configured when pdp is enabled", err.Error())
}

func TestValidatePDPEnvAuth(t *testing.T) {
	cacheIDs := map[string]struct{}{}

	tests := []struct {
		name string
		auth *Auth
	}{
		{
			name: "env JWT",
			auth: &Auth{Envs: map[string]AuthOptions{
				"prod": {JWT: &JWT{SecretKey: "secret"}},
			}},
		},
		{
			name: "env OIDC",
			auth: &Auth{Envs: map[string]AuthOptions{
				"prod": {OIDC: &OIDC{AuthURLs: []string{"https://idp"}}},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pdp := &PDPClient{Enabled: true, Addr: "pdp:9000"}
			require.NoError(t, validatePDP(pdp, cacheIDs, tt.auth))
		})
	}
}

func TestValidatePDPEmptyEnvAuth(t *testing.T) {
	auth := &Auth{Envs: map[string]AuthOptions{
		"prod": {},
	}}

	err := validatePDP(
		&PDPClient{Enabled: true, Addr: "pdp:9000"},
		map[string]struct{}{},
		auth,
	)
	require.EqualError(
		t,
		err,
		"clients.pdp: server.auth must be configured when pdp is enabled",
	)
}

func TestValidatePDPUnknownCacheID(t *testing.T) {
	cacheIDs := map[string]struct{}{}
	auth := &Auth{Options: AuthOptions{JWT: &JWT{}}}

	err := validatePDP(&PDPClient{Enabled: true, Addr: "pdp:9000", Cache: &HandlerCache{ID: "unknown"}}, cacheIDs, auth)
	require.Equal(t, `clients.pdp.cache.id "unknown" not found in cache`, err.Error())
}

func TestValidatePDPOIDCAuth(t *testing.T) {
	cacheIDs := map[string]struct{}{}
	auth := &Auth{Options: AuthOptions{OIDC: &OIDC{AuthURLs: []string{"https://idp"}}}}

	require.NoError(t, validatePDP(&PDPClient{Enabled: true, Addr: "pdp:9000"}, cacheIDs, auth))
}

func TestValidatePDPCacheTTLKept(t *testing.T) {
	cacheIDs := map[string]struct{}{"inmem": {}}
	auth := &Auth{Options: AuthOptions{JWT: &JWT{}}}
	pdp := &PDPClient{
		Enabled: true,
		Addr:    "pdp:9000",
		Cache:   &HandlerCache{ID: "inmem", TTL: time.Hour},
	}

	require.NoError(t, validatePDP(pdp, cacheIDs, auth))
	require.Equal(t, time.Hour, pdp.Cache.TTL)
}
