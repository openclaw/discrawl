//go:build unix || windows

package cli

import (
	"context"
	"fmt"
	"os"
	"time"
)

func acquireSyncLockWithMetadata(ctx context.Context, path, metadata string) (func() error, error) {
	release, _, err := acquireSyncFile(ctx, path, metadata, true)
	return release, err
}

func tryAcquireSyncLockWithMetadata(path, metadata string) (func() error, bool, error) {
	return acquireSyncFile(context.Background(), path, metadata, false)
}

func acquireSyncFile(ctx context.Context, path, metadata string, wait bool) (func() error, bool, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open sync lock: %w", err)
	}
	owned := false
	defer func() {
		if !owned {
			_ = file.Close()
		}
	}()

	var tick <-chan time.Time
	if wait {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	for {
		locked, err := lockSyncFile(file)
		if err != nil {
			return nil, false, fmt.Errorf("acquire sync lock: %w", err)
		}
		if locked {
			break
		}
		if !wait {
			return nil, false, nil
		}
		select {
		case <-ctx.Done():
			return nil, false, syncLockErr(ctx, path)
		case <-tick:
		}
	}
	if err := writeSyncLockMetadataRecord(file, path, []byte(metadata)); err != nil {
		_ = unlockSyncFile(file)
		return nil, false, fmt.Errorf("write sync lock metadata: %w", err)
	}
	owned = true
	return func() error {
		unlockErr := unlockSyncFile(file)
		closeErr := file.Close()
		if unlockErr != nil {
			return unlockErr
		}
		return closeErr
	}, true, nil
}
