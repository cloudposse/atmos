//go:build !windows

package workdir

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/cache"
	"github.com/cloudposse/atmos/pkg/filelock"
)

// metadataLockTimeout bounds how long to wait to acquire the metadata lock
// on Unix. There is no equivalent on Windows: metadata_lock_windows.go performs no
// file locking at all and uses an unrelated post-op sleep, so this constant isn't shared.
const metadataLockTimeout = 500 * time.Millisecond

func init() {
	// Set the platform-specific locking functions.
	withMetadataFileLock = withMetadataFileLockUnix
	loadMetadataWithReadLock = loadMetadataWithReadLockUnix
}

func withMetadataFileLockUnix(metadataFile string, fn func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), metadataLockTimeout)
	defer cancel()

	if err := cache.NewFileLock(metadataFile).WithLockContext(ctx, fn); err != nil {
		if !errors.Is(err, errUtils.ErrCacheLocked) {
			return err
		}
		return errUtils.Build(errUtils.ErrWorkdirMetadata).
			WithCause(err).
			WithExplanation("Failed to acquire metadata lock").
			WithContext("path", metadataFile+".lock").
			Err()
	}
	return nil
}

func loadMetadataWithReadLockUnix(metadataFile string) (*WorkdirMetadata, error) {
	var metadata *WorkdirMetadata
	// Owner checks treat a skipped read as missing provenance. Give readers
	// the same acquisition budget as writers, even under scheduler pressure.
	ctx, cancel := context.WithTimeout(context.Background(), metadataLockTimeout)
	defer cancel()
	err := filelock.New(metadataFile+".lock").WithShared(ctx, func() error {
		data, err := os.ReadFile(metadataFile)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return errUtils.Build(errUtils.ErrWorkdirMetadata).
				WithCause(err).
				WithExplanation("Failed to read metadata file").
				WithContext("path", metadataFile).
				Err()
		}

		var value WorkdirMetadata
		if err := json.Unmarshal(data, &value); err != nil {
			return errUtils.Build(errUtils.ErrWorkdirMetadata).
				WithCause(err).
				WithExplanation("Failed to unmarshal metadata").
				WithContext("path", metadataFile).
				Err()
		}
		metadata = &value
		return nil
	})
	if errors.Is(err, filelock.ErrAcquire) {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil
		}
		return nil, errUtils.Build(errUtils.ErrWorkdirMetadata).
			WithCause(err).
			WithExplanation("Failed to acquire read lock for metadata").
			WithContext("path", metadataFile+".lock").
			Err()
	}
	if err != nil {
		return nil, err
	}
	return metadata, nil
}
