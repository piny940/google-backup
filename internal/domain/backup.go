package domain

import (
	"context"
	"io"
)

type BackupStorage interface {
	Put(ctx context.Context, srcDir, destPath string) error
}
type Meta2Exif interface {
	Run(ctx context.Context, dir string) error
}
type FileStorage interface {
	ListDirs(ctx context.Context, dir string) ([]string, error)
	ListFiles(ctx context.Context, dir string) ([]string, error)
	ReadFile(name string) ([]byte, error)
	Remove(name string) error
	Rename(oldName, newName string) error
	Exists(name string) (bool, error)
	WriteZip(w io.Writer, dir string) error
}
