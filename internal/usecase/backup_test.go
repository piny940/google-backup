package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google-backup/internal/infrastructure"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

const testBucket = "test-bucket"

func TestBackup(t *testing.T) {
	setupS3mock(t)

	fileStorage := infrastructure.NewLocalFileStorage()
	exifTool, err := infrastructure.NewExifTool()
	if err != nil {
		t.Fatalf("failed to initialize exiftool: %v", err)
	}
	meta2Exif := NewMeta2ExifUsecase(exifTool, fileStorage, false)
	backupStorage, err := infrastructure.NewS3Client(t.Context(), infrastructure.S3Options{
		Bucket:        testBucket,
		FileStorage:   fileStorage,
		UsePathStyle:  true,
		PartSizeBytes: 5 * 1024 * 1024,
	})
	if err != nil {
		t.Fatalf("failed to initialize S3Client: %v", err)
	}
	driveClient, err := infrastructure.NewGoogleDriveClient(t.Context())
	if err != nil {
		t.Fatalf("failed to initialize GoogleDriveClient: %v", err)
	}
	u := NewBackupUsecase(meta2Exif, backupStorage, fileStorage, driveClient)
	client := newTestS3Client(t)

	service, err := drive.NewService(t.Context(), option.WithScopes(drive.DriveScope))
	if err != nil {
		t.Fatalf("failed to create Google Drive service: %v", err)
	}
	folders, err := service.Files.List().
		Q("'root' in parents and name = 'Takeout' and mimeType = 'application/vnd.google-apps.folder' and trashed = false").
		Fields("files(id)").
		Context(t.Context()).
		Do()
	if err != nil {
		t.Fatalf("failed to find Takeout folder: %v", err)
	}
	if len(folders.Files) != 1 {
		t.Fatalf("expected one Takeout folder, found %d", len(folders.Files))
	}
	takeoutFolderID := folders.Files[0].Id

	suites := []struct {
		name string
		path string
	}{
		{"Simple", "simple"},
	}

	for _, suit := range suites {
		t.Run(suit.name, func(t *testing.T) {
			srcFilePath := filepath.Join("testfiles/backup", suit.path, "src")
			expectedFilePath := filepath.Join("testfiles/backup", suit.path, "expected")

			tmpDir := t.TempDir()
			zipPath := filepath.Join(tmpDir, "takeout.zip")
			outPath := filepath.Join(tmpDir, "out")
			prefix := suit.path + "/"

			// 実験で使うTakeoutのzipファイルをアップロード
			zipFile, err := os.Create(zipPath)
			if err != nil {
				t.Fatalf("failed to create zip file: %v", err)
			}
			defer zipFile.Close()
			if err := fileStorage.Zip(zipFile, filepath.Join(srcFilePath, suit.path)); err != nil {
				t.Fatalf("failed to zip test files: %v", err)
			}
			if _, err := zipFile.Seek(0, io.SeekStart); err != nil {
				t.Fatalf("failed to seek zip file: %v", err)
			}
			if _, err := service.Files.Create(&drive.File{
				Name:    "takeout-20261202T203049Z-3-011.zip",
				Parents: []string{takeoutFolderID},
			}).Media(zipFile).Context(t.Context()).Do(); err != nil {
				t.Fatalf("failed to upload takeout: %v", err)
			}

			t.Cleanup(func() {
				ctx := context.WithoutCancel(t.Context())
				keys, err := listKeys(ctx, client, prefix)
				if err != nil {
					t.Errorf("failed to list objects: %v", err)
					return
				}
				for _, key := range keys {
					if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{
						Bucket: aws.String(testBucket),
						Key:    aws.String(key),
					}); err != nil {
						t.Errorf("failed to delete object %s: %v", key, err)
					}
				}
			})

			if err := u.Backup(t.Context(), suit.path); err != nil {
				t.Fatalf("failed to back up: %v", err)
			}

			downloadAndExtract(t, client, prefix, outPath)
			assertSameDir(t, filepath.Join(expectedFilePath, suit.path), outPath)
		})
	}
}

func TestBackupPhotoTakeout(t *testing.T) {
	setupS3mock(t)

	fileStorage := infrastructure.NewLocalFileStorage()
	exifTool, err := infrastructure.NewExifTool()
	if err != nil {
		t.Fatalf("failed to initialize exiftool: %v", err)
	}
	meta2Exif := NewMeta2ExifUsecase(exifTool, fileStorage, false)
	backupStorage, err := infrastructure.NewS3Client(t.Context(), infrastructure.S3Options{
		Bucket:        testBucket,
		FileStorage:   fileStorage,
		UsePathStyle:  true,
		PartSizeBytes: 5 * 1024 * 1024, // 5MiB
	})
	if err != nil {
		t.Fatalf("failed to initialize S3Client: %v", err)
	}
	u := NewBackupUsecase(meta2Exif, backupStorage, fileStorage, nil)
	client := newTestS3Client(t)

	suites := []struct {
		name string
		path string
	}{
		{"Simple", "simple"},
	}

	for _, suit := range suites {
		t.Run(suit.name, func(t *testing.T) {
			srcFilePath := filepath.Join("testfiles/backup", suit.path, "src")
			expectedFilePath := filepath.Join("testfiles/backup", suit.path, "expected")

			tmpDir := t.TempDir()
			takeoutPath := filepath.Join(tmpDir, "Takeout")
			outPath := filepath.Join(tmpDir, "out")
			prefix := suit.path + "/"

			// 実験ファイルを準備
			srcPath := filepath.Join(srcFilePath, suit.path, "Takeout")
			if err := os.CopyFS(takeoutPath, os.DirFS(srcPath)); err != nil {
				t.Fatalf("failed to copy test files: %v", err)
			}

			t.Cleanup(func() {
				// t.Context()はCleanupの直前にキャンセルされる
				ctx := context.WithoutCancel(t.Context())
				keys, err := listKeys(ctx, client, prefix)
				if err != nil {
					t.Errorf("failed to list objects: %v", err)
					return
				}
				for _, key := range keys {
					if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{
						Bucket: aws.String(testBucket),
						Key:    aws.String(key),
					}); err != nil {
						t.Errorf("failed to delete object %s: %v", key, err)
					}
				}
			})

			// 実行
			if err := u.BackupPhotoTakeout(t.Context(), takeoutPath, suit.path); err != nil {
				t.Fatalf("failed to back up takeout: %v", err)
			}

			// 想定と一致するかチェック
			downloadAndExtract(t, client, prefix, outPath)
			assertSameDir(t, filepath.Join(expectedFilePath, suit.path), outPath)
		})
	}
}

func newTestS3Client(t *testing.T) *s3.Client {
	t.Helper()
	cfg, err := config.LoadDefaultConfig(t.Context())
	if err != nil {
		t.Fatalf("failed to load AWS config: %v", err)
	}
	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = true
	})
}

func listKeys(ctx context.Context, client *s3.Client, prefix string) ([]string, error) {
	var keys []string
	paginator := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{
		Bucket: aws.String(testBucket),
		Prefix: aws.String(prefix),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", prefix, err)
		}
		for _, object := range page.Contents {
			keys = append(keys, aws.ToString(object.Key))
		}
	}
	return keys, nil
}

// downloadAndExtract はprefix以下のzipをすべてダウンロードし、
// outDir/<prefixと.zipを除いたキー> に展開する
func downloadAndExtract(t *testing.T, client *s3.Client, prefix, outDir string) {
	t.Helper()
	keys, err := listKeys(t.Context(), client, prefix)
	if err != nil {
		t.Fatalf("failed to list objects: %v", err)
	}
	// 何もアップロードされていない場合も比較できるようにする
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("failed to create %s: %v", outDir, err)
	}
	zipPath := filepath.Join(t.TempDir(), "download.zip")
	for _, key := range keys {
		name, ok := strings.CutSuffix(strings.TrimPrefix(key, prefix), ".zip")
		if !ok {
			t.Fatalf("uploaded object is not a zip file: %s", key)
		}
		if err := download(t.Context(), client, key, zipPath); err != nil {
			t.Fatalf("failed to download %s: %v", key, err)
		}
		if err := extract(zipPath, filepath.Join(outDir, filepath.FromSlash(name))); err != nil {
			t.Fatalf("failed to extract %s: %v", key, err)
		}
	}
}

func download(ctx context.Context, client *s3.Client, key, destPath string) error {
	object, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(testBucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return err
	}
	defer object.Body.Close()
	file, err := os.Create(destPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, object.Body); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func extract(zipPath, destDir string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()
	return os.CopyFS(destDir, reader)
}

// listEntries はdir以下のファイルとディレクトリを再帰的に読み、
// dirからの相対パスをキーにして返す
func listEntries(t *testing.T, dir string) map[string]fs.DirEntry {
	t.Helper()
	entries := map[string]fs.DirEntry{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel != "." {
			entries[rel] = entry
		}
		return nil
	})
	if err != nil {
		t.Fatalf("failed to walk %s: %v", dir, err)
	}
	return entries
}

// assertSameDir は2つのディレクトリの構成とファイルの中身が一致することを確認する
func assertSameDir(t *testing.T, expectedDir, actualDir string) {
	t.Helper()
	expectedEntries := listEntries(t, expectedDir)
	actualEntries := listEntries(t, actualDir)

	for _, rel := range slices.Sorted(maps.Keys(actualEntries)) {
		if _, ok := expectedEntries[rel]; !ok {
			t.Errorf("unexpected path exists: %s", rel)
		}
	}
	for _, rel := range slices.Sorted(maps.Keys(expectedEntries)) {
		expectedEntry := expectedEntries[rel]
		actualEntry, ok := actualEntries[rel]
		if !ok {
			t.Errorf("expected path does not exist: %s", rel)
			continue
		}
		if expectedEntry.Type() != actualEntry.Type() {
			t.Errorf("type of %s does not match: expected %v, actual %v", rel, expectedEntry.Type(), actualEntry.Type())
			continue
		}
		if expectedEntry.IsDir() {
			continue
		}
		expected, err := os.ReadFile(filepath.Join(expectedDir, rel))
		if err != nil {
			t.Fatalf("failed to read expected file %s: %v", rel, err)
		}
		actual, err := os.ReadFile(filepath.Join(actualDir, rel))
		if err != nil {
			t.Fatalf("failed to read actual file %s: %v", rel, err)
		}
		if !bytes.Equal(expected, actual) {
			t.Errorf("actual file is not equal to expected file: %s", rel)
		}
	}
}

func setupS3mock(t *testing.T) {
	t.Helper()

	// ローカルのS3Mockに接続する
	t.Setenv("AWS_ENDPOINT_URL_S3", "http://localhost:9090")
	t.Setenv("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "false")
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "dummy")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "dummy")
	t.Setenv("AWS_SESSION_TOKEN", "")
}
