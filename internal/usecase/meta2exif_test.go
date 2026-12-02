package usecase

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"google-backup/internal/infrastructure"
)

func TestMeta2ExifRun(t *testing.T) {
	const exifFilePath = "testfiles/meta2exif"
	suites := []struct {
		name string
		path string
	}{
		{"撮影日時が正常に書き込まれる", "takentime-only"},
		{"撮影場所が正常に書き込まれる", "geodata"},
		{"すでにあるEXIFは上書きしない", "no-override"},
		{"対応する写真がないJSONは削除する", "unused-json"},
		{"XMPタグが重複していてもエラーが発生しない", "duplicate-xmp"},
		{"PersonInImageは書き込まない", "person-in-image"},
		{"動画に撮影日時、場所が書き込まれる", "video"},
		{"ファイル名に重複があっても正常に解決される", "duplicate-filename"},
		{"ファイルの拡張子が実際のファイル形式と違う場合は付け替えられる", "rename-ext"},
		{"ファイルの拡張子が実際のファイル形式と違って、改名後ファイル名が重複した場合、suffixがつけられる", "rename-ext-duplicate"},
		{"RIFFが破損してても無視する", "RIFF-broken"},
	}

	for _, suit := range suites {
		t.Run(suit.name, func(t *testing.T) {
			fileStorage := infrastructure.NewLocalFileStorage()
			srcPath := filepath.Join(exifFilePath, suit.path, "src")
			expectedPath := filepath.Join(exifFilePath, suit.path, "expected")
			targetPath := filepath.Join(t.TempDir(), suit.path, "work")

			// 実験ファイルを準備
			if err := os.CopyFS(targetPath, os.DirFS(srcPath)); err != nil {
				t.Fatalf("failed to copy test files: %v", err)
			}

			// 実行
			exifTool, err := infrastructure.NewExifTool()
			if err != nil {
				t.Fatalf("failed to initialize ExifTool: %v", err)
			}
			tool := NewMeta2ExifUsecase(exifTool, fileStorage, true)
			if err := tool.Run(t.Context(), targetPath); err != nil {
				t.Fatalf("failed to run ExifTool: %v", err)
			}

			// 想定と一致するかチェック
			expectedFiles, err := fileStorage.ListFiles(t.Context(), expectedPath)
			if err != nil {
				t.Fatalf("failed to list expected files: %v", err)
			}
			actualFiles, err := fileStorage.ListFiles(t.Context(), targetPath)
			if err != nil {
				t.Fatalf("failed to list out files: %v", err)
			}
			if len(expectedFiles) != len(actualFiles) {
				t.Errorf("the number of out files is not equal to the number of expected files")
			}
			for _, filename := range actualFiles {
				actual, err := os.ReadFile(filepath.Join(targetPath, filename))
				if err != nil {
					t.Fatalf("failed to read actual file %s: %v", filename, err)
				}
				expected, err := os.ReadFile(filepath.Join(expectedPath, filename))
				if err != nil {
					t.Fatalf("failed to read expected file %s: %v", filename, err)
				}
				if !bytes.Equal(actual, expected) {
					t.Errorf("actual file is not equal to expected file: %s", filename)
				}
			}
		})
	}
}
