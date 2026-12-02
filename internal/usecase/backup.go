package usecase

import (
	"context"
	"fmt"
	"google-backup/internal/domain"
	"log/slog"
	"path"
	"path/filepath"
)

type BackupUsecase struct {
	Meta2Exif     domain.Meta2Exif
	BackupStorage domain.BackupStorage
	FileStorage   domain.FileStorage
}

type IBackupUsecase interface {
	BackupPhotoTakeout(ctx context.Context, takeoutPath, destPath string) error
}

func NewBackupUsecase(
	meta2Exif domain.Meta2Exif,
	backupStorage domain.BackupStorage,
	fileStorage domain.FileStorage,
) *BackupUsecase {
	return &BackupUsecase{
		Meta2Exif:     meta2Exif,
		BackupStorage: backupStorage,
		FileStorage:   fileStorage,
	}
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
