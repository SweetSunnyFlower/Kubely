// Package integration instantiates git/registry providers from stored, encrypted config.
package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	gitp "github.com/kubely/kubely/internal/provider/git"
	"github.com/kubely/kubely/internal/provider/registry"
	"github.com/kubely/kubely/internal/secret"
	"github.com/kubely/kubely/internal/store"
)

const (
	KindGit      = "git"
	KindRegistry = "registry"
)

type Service struct {
	store *store.Store
	box   *secret.Box
}

func NewService(st *store.Store, box *secret.Box) *Service { return &Service{store: st, box: box} }

type pinger interface {
	Ping(ctx context.Context) error
}

func build(kind, provider string, cfg json.RawMessage) (pinger, error) {
	switch kind {
	case KindGit:
		return gitp.New(provider, cfg)
	case KindRegistry:
		return registry.New(provider, cfg)
	}
	return nil, fmt.Errorf("unknown integration kind %q", kind)
}

// Validate checks that the provider exists, accepts the config, and is reachable.
func (s *Service) Validate(ctx context.Context, kind, provider string, cfg json.RawMessage) error {
	p, err := build(kind, provider, cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := p.Ping(ctx); err != nil {
		return fmt.Errorf("connection test failed: %w", err)
	}
	return nil
}

func (s *Service) config(in store.Integration) (json.RawMessage, error) {
	return s.box.Open(in.ConfigEnc)
}

func (s *Service) Ping(ctx context.Context, in store.Integration) error {
	cfg, err := s.config(in)
	if err != nil {
		return err
	}
	return s.Validate(ctx, in.Kind, in.Provider, cfg)
}

func (s *Service) Git(ctx context.Context, id int64) (gitp.Provider, error) {
	in, err := s.store.GetIntegration(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Kind != KindGit {
		return nil, fmt.Errorf("integration %d is not a git integration", id)
	}
	cfg, err := s.config(in)
	if err != nil {
		return nil, err
	}
	return gitp.New(in.Provider, cfg)
}

func (s *Service) Registry(ctx context.Context, id int64) (registry.Provider, error) {
	in, err := s.store.GetIntegration(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Kind != KindRegistry {
		return nil, fmt.Errorf("integration %d is not a registry integration", id)
	}
	cfg, err := s.config(in)
	if err != nil {
		return nil, err
	}
	return registry.New(in.Provider, cfg)
}
