package usecase

import (
	"context"
	"fmt"
	"google-backup/internal/domain"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

type BackupUsecase struct {
	Meta2Exif      IMeta2Exif
	BackupStorage  domain.BackupStorage
	FileStorage    domain.FileStorage
	TakeoutStorage domain.TakeoutStorage
}

type IBackupUsecase interface {
	BackupPhotoTakeout(ctx context.Context, takeoutPath, destPath string) error
}

func NewBackupUsecase(
	meta2Exif IMeta2Exif,
	backupStorage domain.BackupStorage,
	fileStorage domain.FileStorage,
	takeoutStorage domain.TakeoutStorage,
) *BackupUsecase {
	return &BackupUsecase{
		Meta2Exif:      meta2Exif,
		BackupStorage:  backupStorage,
		FileStorage:    fileStorage,
		TakeoutStorage: takeoutStorage,
	}
}

const takeoutFolder = "Takeout"

func (u *BackupUsecase) Backup(ctx context.Context, destPath string) error {
	var takeoutRegexp = regexp.MustCompile("^takeout-20[0-9]{6}T[0-9]{6}Z-[0-9]+-[0-9]{3}[.]zip$")
	slog.Info("start backup")
	files, err := u.TakeoutStorage.ListFiles(ctx, takeoutFolder)
	if err != nil {
		return fmt.Errorf("failed to list files in Takeout/: %w", err)
	}
	takeoutFiles := make([]string, 0)
	for _, filename := range files {
		if takeoutRegexp.MatchString(filename) {
			takeoutFiles = append(takeoutFiles, filename)
		}
	}
	if len(takeoutFiles) == 0 {
		slog.Info("the number of takeout files is zero, return.")
		return nil
	}
	for _, filename := range takeoutFiles {
		if !takeoutRegexp.MatchString(filename) {
			continue
		}
		slog.Info(fmt.Sprintf("start download of %s", filename))
		takeoutPath, err := u.downloadTakeout(ctx, filename)
		if err != nil {
			return fmt.Errorf("failed to download takeout: %w", err)
		}
		if err := u.BackupPhotoTakeout(ctx, takeoutPath, destPath); err != nil {
			return fmt.Errorf("failed to backup photo takeout: %w", err)
		}
		if err := u.TakeoutStorage.Remove(ctx, filepath.Join(takeoutFolder, filename)); err != nil {
			return fmt.Errorf("failed to remove takeout from drive: %w", err)
		}
	}
	return nil
}

func (u *BackupUsecase) downloadTakeout(ctx context.Context, filename string) (path string, err error) {
	workDir := filepath.Join(os.TempDir(), "google-backup")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create work directory: %w", err)
	}
	zipPath := filepath.Join(workDir, filename)
	takeoutFile, err := os.Create(zipPath)
	if err != nil {
		return "", fmt.Errorf("failed to create takeout file: %w", err)
	}
	defer takeoutFile.Close()
	if err := u.TakeoutStorage.Download(ctx, filepath.Join(takeoutFolder, filename), takeoutFile); err != nil {
		return "", fmt.Errorf("failed to download takeout file: %w", err)
	}
	info, err := takeoutFile.Stat()
	if err != nil {
		return "", fmt.Errorf("failed to stat takeout file: %w", err)
	}
	extractDir := filepath.Join(workDir, strings.TrimSuffix(filename, ".zip"))
	if err := u.FileStorage.Unzip(takeoutFile, info.Size(), extractDir); err != nil {
		return "", fmt.Errorf("failed to unzip takeout file: %w", err)
	}
	if err := takeoutFile.Close(); err != nil {
		return "", fmt.Errorf("failed to close takeout file: %w", err)
	}
	if err := u.FileStorage.Remove(zipPath); err != nil {
		return "", fmt.Errorf("failed to remove takeout file: %w", err)
	}
	return filepath.Join(extractDir, takeoutFolder), nil
}

func (u *BackupUsecase) BackupPhotoTakeout(ctx context.Context, takeoutPath, destPath string) error {
	const photoDirname = "Google フォト"

	photoPath := filepath.Join(takeoutPath, photoDirname)
	names, err := u.FileStorage.ListDirs(ctx, photoPath)
	if err != nil {
		return fmt.Errorf("list photo directories: %w", err)
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir := filepath.Join(photoPath, name)
		slog.Info(fmt.Sprintf("start meta2exif of %s", dir))
		if err := u.Meta2Exif.Run(ctx, dir); err != nil {
			return fmt.Errorf("restore exif in %s: %w", dir, err)
		}
		slog.Info(fmt.Sprintf("start upload of %s", dir))
		if err := u.BackupStorage.Put(ctx, dir, path.Join(destPath, name)); err != nil {
			return fmt.Errorf("back up %s: %w", dir, err)
		}
	}
	return nil
}
