package domain

import "context"

type BackupStorage interface {
	Put(ctx context.Context, srcDir, destPath string) error
}
type Meta2Exif interface {
	Run(ctx context.Context, dir string) error
}
