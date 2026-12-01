package infrastructure

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"google-backup/internal/domain"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const partSizeBytes = 64 * 1024 * 1024 // 64MiB

var _ domain.BackupStorage = (*S3Client)(nil)

type S3Client struct {
	LocalPath string

	bucket       string
	checksumType types.ChecksumType
	uploader     *transfermanager.Client
}

type S3Options struct {
	Bucket        string
	LocalPath     string
	UsePathStyle  bool
	PartSizeBytes int64
	ChecksumType  types.ChecksumType
}

func NewS3Client(ctx context.Context, opts S3Options) (*S3Client, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = opts.UsePathStyle
	})
	uploader := transfermanager.New(client, func(o *transfermanager.Options) {
		o.PartSizeBytes = opts.PartSizeBytes
		o.MultipartUploadThreshold = opts.PartSizeBytes
	})
	return &S3Client{
		LocalPath:    opts.LocalPath,
		bucket:       opts.Bucket,
		checksumType: opts.ChecksumType,
		uploader:     uploader,
	}, nil
}

// Put compresses LocalPath/srcDir and uploads it as destPath.zip while the
// archive is still being written.
func (c *S3Client) Put(ctx context.Context, srcDir, destPath string) error {
	src := filepath.Join(c.LocalPath, srcDir)
	key := destPath + ".zip"

	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Passing a failure to the reader aborts the upload, so a truncated
		// archive is never stored.
		pw.CloseWithError(writeZip(pw, src))
	}()

	_, err := c.uploader.UploadObject(ctx, &transfermanager.UploadObjectInput{
		Bucket:       aws.String(c.bucket),
		Key:          aws.String(key),
		Body:         pr,
		StorageClass: types.StorageClassDeepArchive,
		ChecksumType: c.checksumType,
	})
	// Unblock the writer if the upload stopped before reading everything.
	pr.CloseWithError(err)
	<-done

	if err != nil {
		return fmt.Errorf("back up %s to s3://%s/%s: %w", src, c.bucket, key, err)
	}
	return nil
}

func writeZip(w io.Writer, dir string) error {
	zw := zip.NewWriter(w)
	if err := zw.AddFS(os.DirFS(dir)); err != nil {
		return fmt.Errorf("compress %s: %w", dir, err)
	}
	return zw.Close()
}
