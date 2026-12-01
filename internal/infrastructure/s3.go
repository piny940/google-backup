package infrastructure

import (
	"context"
	"fmt"
	"io"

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
	FileStorage domain.FileStorage

	bucket       string
	checksumType types.ChecksumType
	uploader     *transfermanager.Client
}

type S3Options struct {
	Bucket        string
	FileStorage   domain.FileStorage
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
		FileStorage:  opts.FileStorage,
		bucket:       opts.Bucket,
		checksumType: opts.ChecksumType,
		uploader:     uploader,
	}, nil
}

// Put compresses srcDir and uploads it as destPath.zip while the
// archive is still being written.
func (c *S3Client) Put(ctx context.Context, srcDir, destPath string) error {
	key := destPath + ".zip"

	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Passing a failure to the reader aborts the upload, so a truncated
		// archive is never stored.
		pw.CloseWithError(c.FileStorage.WriteZip(pw, srcDir))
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
		return fmt.Errorf("back up %s to s3://%s/%s: %w", srcDir, c.bucket, key, err)
	}
	return nil
}
