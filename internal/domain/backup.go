package domain

import "context"

type BackupStorage interface {
	Put(ctx context.Context, srcDir, destPath string) error
}
