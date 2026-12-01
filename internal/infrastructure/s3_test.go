package infrastructure

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestS3Put(t *testing.T) {
	const s3FilePath = "../../test/files/s3"
	const bucket = "test-bucket"

	// ローカルのS3Mockに接続する
	t.Setenv("AWS_ENDPOINT_URL_S3", "http://localhost:9090")
	t.Setenv("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "false")
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "dummy")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "dummy")
	t.Setenv("AWS_SESSION_TOKEN", "")

	suites := []struct {
		name string
		path string
	}{
		{"分割アップロードがないファイル", "small"},
		{"分割アップロードされるファイル", "large"},
	}

	for _, suit := range suites {
		t.Run(suit.name, func(t *testing.T) {
			fileStorage := NewLocalFileStorage()

			client, err := NewS3Client(t.Context(), S3Options{
				Bucket:        bucket,
				FileStorage:   fileStorage,
				UsePathStyle:  true,
				PartSizeBytes: 5 * 1024 * 1024, // 5MiB
				// S3MockはHTTP接続だとUploadPartの応答にチェックサムを返さず、
				// COMPOSITEでは分割アップロードを完了できない
				ChecksumType: types.ChecksumTypeFullObject,
			})
			if err != nil {
				t.Fatalf("failed to initialize S3Client: %v", err)
			}

			t.Cleanup(func() {
				// t.Context()はCleanupの直前にキャンセルされる
				ctx := context.WithoutCancel(t.Context())
				cfg, err := config.LoadDefaultConfig(ctx)
				if err != nil {
					t.Errorf("failed to load AWS config: %v", err)
					return
				}
				s3Client := s3.NewFromConfig(cfg, func(o *s3.Options) {
					o.UsePathStyle = true
				})
				if _, err := s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
					Bucket: aws.String(bucket),
					Key:    aws.String(suit.path + ".zip"),
				}); err != nil {
					t.Errorf("failed to delete object: %v", err)
				}
			})

			if err := client.Put(t.Context(), path.Join(s3FilePath, suit.path), suit.path); err != nil {
				t.Fatalf("failed to put file: %v", err)
			}

			// ダウンロード
			tmpDir := t.TempDir()
			zipPath := path.Join(tmpDir, suit.path+".zip")
			zipFile, err := os.Create(zipPath)
			if err != nil {
				t.Fatalf("failed to create zip file: %v", err)
			}
			defer zipFile.Close()
			if _, err := client.uploader.DownloadObject(t.Context(), &transfermanager.DownloadObjectInput{
				Bucket:   aws.String(bucket),
				Key:      aws.String(suit.path + ".zip"),
				WriterAt: zipFile,
			}); err != nil {
				t.Fatalf("failed to download file: %v", err)
			}

			// 展開
			zipReader, err := zip.OpenReader(zipPath)
			if err != nil {
				t.Fatalf("failed to open zip: %v", err)
			}
			defer zipReader.Close()
			outPath := path.Join(tmpDir, "out")
			if err := os.CopyFS(outPath, zipReader); err != nil {
				t.Fatalf("failed to extract zip: %v", err)
			}

			// アップロードしたファイルと一致するかチェック
			srcPath := path.Join(s3FilePath, suit.path)
			expectedFiles, err := fileStorage.ListFiles(t.Context(), srcPath)
			if err != nil {
				t.Fatalf("failed to list expected files: %v", err)
			}
			actualFiles, err := fileStorage.ListFiles(t.Context(), outPath)
			if err != nil {
				t.Fatalf("failed to list actual files: %v", err)
			}
			if !slices.Equal(expectedFiles, actualFiles) {
				t.Fatalf("files do not match: expected %v, actual %v", expectedFiles, actualFiles)
			}
			for _, filename := range expectedFiles {
				expected, err := os.ReadFile(path.Join(srcPath, filename))
				if err != nil {
					t.Fatalf("failed to read expected file %s: %v", filename, err)
				}
				actual, err := os.ReadFile(path.Join(outPath, filename))
				if err != nil {
					t.Fatalf("failed to read actual file %s: %v", filename, err)
				}
				if !bytes.Equal(expected, actual) {
					t.Errorf("actual file is not equal to expected file: %s", filename)
				}
			}
		})
	}
}
