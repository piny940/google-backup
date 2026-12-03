package domain

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
)

var (
	ImageExtensions = []string{
		"jpg", "png", "heic", "avif", "webp", "tif", "jxl", "psd", "dng", "cr2",
		"cr3", "nef", "nrw", "arw", "orf", "raf", "rw2", "pef", "srw",
	}
	VideoExtensions = []string{"mp4", "mov", "3gp", "3g2"}

	ExtensionAliases = map[string]string{
		"jpeg": "jpg", "jpe": "jpg", "mpo": "jpg",
		"tiff": "tif",
		"heif": "heic", "hif": "heic", "heics": "heic", "heifs": "heic",
		"m4v": "mp4",
		"qt":  "mov", "3gpp": "3gp", "3gp2": "3g2",
	}

	ErrTrivialExif = errors.New("trivial exif error")
)

func CanonicalExtension(ext string) string {
	ext = strings.ToLower(ext)
	if canonical, ok := ExtensionAliases[ext]; ok {
		return canonical
	}
	return ext
}

type BackupStorage interface {
	Put(ctx context.Context, srcDir, destPath string) error
}
type Photo interface {
	FileType() string
	IsVideo() bool
}
type ExifTool[P Photo] interface {
	Read(ctx context.Context, path string) (P, error)
	WriteMissing(ctx context.Context, path string, photo P, meta PhotoMeta) error
}
type PhotoMeta struct {
	TakenAt     *time.Time
	Location    *Geo
	Description string
}
type Geo struct {
	Latitude  float64
	Longitude float64
	Altitude  float64
}
type TakeoutStorage interface {
	ListFiles(ctx context.Context, dir string) ([]string, error)
	Download(ctx context.Context, filename string, w io.Writer) error
	Remove(ctx context.Context, filename string) error
}
type FileStorage interface {
	ListDirs(ctx context.Context, dir string) ([]string, error)
	ListFiles(ctx context.Context, dir string) ([]string, error)
	ReadFile(name string) ([]byte, error)
	Remove(name string) error
	Rename(oldName, newName string) error
	Exists(name string) (bool, error)
	Zip(w io.Writer, dir string) error
	Unzip(r io.ReaderAt, size int64, destDir string) error
}
type ErrorNotifier interface {
	Notify(err error) error
}
