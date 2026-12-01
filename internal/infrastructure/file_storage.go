package infrastructure

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"google-backup/internal/domain"
)

var _ domain.FileStorage = (*LocalFileStorage)(nil)

type LocalFileStorage struct{}

func NewLocalFileStorage() *LocalFileStorage {
	return &LocalFileStorage{}
}

func (s *LocalFileStorage) ListDirs(ctx context.Context, dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func (s *LocalFileStorage) ListFiles(ctx context.Context, dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func (s *LocalFileStorage) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name)
}

func (s *LocalFileStorage) Remove(name string) error {
	return os.Remove(name)
}

func (s *LocalFileStorage) Rename(oldName, newName string) error {
	return os.Rename(oldName, newName)
}

func (s *LocalFileStorage) Exists(name string) (bool, error) {
	_, err := os.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *LocalFileStorage) WriteZip(w io.Writer, dir string) error {
	zw := zip.NewWriter(w)
	if err := zw.AddFS(os.DirFS(dir)); err != nil {
		return fmt.Errorf("compress %s: %w", dir, err)
	}
	return zw.Close()
}
