package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path"
	"syscall"
	"time"

	"google-backup/internal/infrastructure"
	"google-backup/internal/usecase"
)

const (
	bucket        = "google-backup.piny940.com"
	partSizeBytes = 64 * 1024 * 1024
)

func main() {
	notifier, err := infrastructure.NewSlackNotifier()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if notifyErr := notifier.Notify(err); notifyErr != nil {
			fmt.Fprintln(os.Stderr, notifyErr)
		}
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: backup <path>")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	destPath := path.Join(os.Args[1], time.Now().Format(time.DateOnly))

	fileStorage := infrastructure.NewLocalFileStorage()
	exifTool, err := infrastructure.NewExifTool()
	if err != nil {
		return fmt.Errorf("initialize exiftool: %w", err)
	}
	meta2Exif := usecase.NewMeta2ExifUsecase(exifTool, fileStorage, true)
	backupStorage, err := infrastructure.NewS3Client(ctx, infrastructure.S3Options{
		Bucket:        bucket,
		FileStorage:   fileStorage,
		PartSizeBytes: partSizeBytes,
	})
	if err != nil {
		return fmt.Errorf("initialize S3 client: %w", err)
	}
	driveClient, err := infrastructure.NewGoogleDriveClient(ctx)
	if err != nil {
		return fmt.Errorf("initialize Google Drive client: %w", err)
	}

	u := usecase.NewBackupUsecase(meta2Exif, backupStorage, fileStorage, driveClient)
	return u.Backup(ctx, destPath)
}
