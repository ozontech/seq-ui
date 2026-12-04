package loader

import (
	"bytes"
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/ozontech/seq-ui/internal/app/config/fnc"
	"github.com/ozontech/seq-ui/internal/app/config/migrate"
	v1 "github.com/ozontech/seq-ui/internal/app/config/v1"
	v2 "github.com/ozontech/seq-ui/internal/app/config/v2"
)

const (
	V1 int = iota + 1
	V2
)

var ErrAlreadyLatestConfigVersion = errors.New("config is already at the latest schema version")

type configMeta struct {
	Version *int `yaml:"version"`
}

// FromFiles merges configs from config paths and parses the result.
func FromFiles(cfgPaths []string) (*v2.Config, error) {
	raw, err := FromFilesRaw(cfgPaths)
	if err != nil {
		return nil, err
	}

	cfg, err := Parse(raw)
	if err != nil {
		return nil, err
	}

	return cfg, nil
}

// FromFilesRaw merges configs from config paths and returns raw result.
func FromFilesRaw(cfgPaths []string) ([]byte, error) {
	root, version, err := mergeFiles(cfgPaths)
	if err != nil {
		return nil, err
	}

	switch version {
	case V1:
		cfgBytes, err := yaml.Marshal(root)
		if err != nil {
			return nil, fmt.Errorf("marshal config v1: %w", err)
		}
		cfgV1, err := decode[v1.Config](cfgBytes, true)
		if err != nil {
			return nil, fmt.Errorf("decode config v1: %w", err)
		}
		cfgBytes, err = encode(migrate.V1ToV2(cfgV1))
		if err != nil {
			return nil, err
		}
		root = nil
		if err := yaml.Unmarshal(cfgBytes, &root); err != nil {
			return nil, fmt.Errorf("unmarshal migrated config: %w", err)
		}
	case V2:
	default:
		return nil, fmt.Errorf("unsupported config version: %d", version)
	}

	mergeEnvOptions(root)

	cfgBytes, err := yaml.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}

	return cfgBytes, nil
}

// Parse parses raw bytes to result struct and validates it.
func Parse(raw []byte) (*v2.Config, error) {
	cfg, err := decode[v2.Config](raw, true)
	if err != nil {
		return nil, fmt.Errorf("decode config v2: %w", err)
	}

	fnc.ApplyFuncs(&cfg)

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	return &cfg, nil
}

func ToLatestVersion(cfgBytes []byte) ([]byte, error) {
	version, err := readVersion(cfgBytes)
	if err != nil {
		return nil, fmt.Errorf("read version: %w", err)
	}

	switch version {
	case V1:
		cfgV1, err := decode[v1.Config](cfgBytes, true)
		if err != nil {
			return nil, fmt.Errorf("parse config v1: %w", err)
		}
		return encode(migrate.V1ToV2(cfgV1))
	case V2:
		return nil, ErrAlreadyLatestConfigVersion
	default:
		return nil, fmt.Errorf("unsupported config version: %d", version)
	}
}

func readVersion(cfgBytes []byte) (int, error) {
	meta, err := decode[configMeta](cfgBytes, false)
	if err != nil {
		return 0, err
	}

	if meta.Version == nil {
		return V1, nil
	}

	return *meta.Version, nil
}

func decode[T any](cfg []byte, strict bool) (T, error) {
	var result T

	decoder := yaml.NewDecoder(bytes.NewReader(cfg))
	decoder.KnownFields(strict)
	if err := decoder.Decode(&result); err != nil {
		return result, err
	}

	return result, nil
}

func encode[T any](cfg T) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(&cfg); err != nil {
		return nil, fmt.Errorf("encode config v2: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("close encoder: %w", err)
	}
	return buf.Bytes(), nil
}
