package migration

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner/backend"
	"github.com/cloudposse/atmos/pkg/provisioner/backend/statestore"
	"github.com/cloudposse/atmos/pkg/schema"
)

// OpenStore builds the reviewed destination only after approval. Both cloud
// destinations use service-side conditional creation, never a read-then-put.
func (d *Destination) OpenStore(ctx context.Context, base string, cfg *schema.AtmosConfiguration) (Store, error) {
	defer perf.Track(cfg, "migration.Destination.OpenStore")()
	if !d.valid() {
		return Store{}, ErrTarget
	}
	if d.Backend == localBackend {
		return localStore(base), nil
	}
	var auth *schema.AuthContext
	var store Store
	var err error
	if d.Backend == s3Backend {
		auth = &schema.AuthContext{AWS: &schema.AWSAuthContext{Profile: d.Profile, Region: d.Region}}
		store, err = statestore.S3(ctx, d.s3Options(auth.AWS))
	} else {
		store, err = statestore.Azure(d.Account, d.Container, protocol.MaxSize)
	}
	if err != nil {
		return Store{}, err
	}
	store.Provision = d.provision(cfg, d.settings(""), auth)
	return store, nil
}

func (d *Destination) provision(cfg *schema.AtmosConfiguration, settings map[string]any, auth *schema.AuthContext) func(context.Context) error {
	return func(ctx context.Context) error {
		exists, err := backend.BackendExists(ctx, cfg, d.Backend, settings, auth)
		if err != nil || exists {
			return err
		}
		if d.KMS != "" {
			return statestore.ErrProtection
		}
		component := map[string]any{"backend_type": d.Backend, "backend": settings, "provision": map[string]any{"backend": map[string]any{"enabled": true}}}
		_, err = backend.ProvisionBackend(ctx, cfg, component, auth)
		return err
	}
}

func localStore(base string) Store {
	return Store{
		Read: func(_ context.Context, key string) ([]byte, error) {
			if err := safePath(base, key); err != nil {
				return nil, err
			}
			f, err := os.Open(filepath.Join(base, key))
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			defer f.Close()
			return readBounded(f)
		},
		Create: func(_ context.Context, key string, b []byte) error { return createFile(base, key, b) },
	}
}

func (d *Destination) s3Options(auth *schema.AWSAuthContext) *statestore.S3Options {
	return &statestore.S3Options{Bucket: d.Bucket, Region: d.Region, Account: d.ExpectedAccount, KMS: d.KMS, Limit: protocol.MaxSize, Auth: auth}
}
