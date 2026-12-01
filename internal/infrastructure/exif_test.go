package infrastructure

import (
	"bytes"
	"os"
	"path"
	"testing"
)

func TestExiftoolRun(t *testing.T) {
	const exifFilePath = "../../test/files/exif"
	suites := []struct {
		name string
		path string
	}{
		{"EXIFが正常に書き込まれる", "simple"},
		{"すでにあるEXIFは上書きしない", "no-override"},
		{"対応する写真がないJSONは削除する", "unused-json"},
	}

	for _, suit := range suites {
		t.Run(suit.name, func(t *testing.T) {
			fileStorage := NewLocalFileStorage()

			// 実験ファイルを準備
			if err := os.RemoveAll(path.Join(exifFilePath, suit.path, "out")); err != nil {
				t.Fatalf("failed to remove out dir: %v", err)
			}
			if err := os.CopyFS(
				path.Join(exifFilePath, suit.path, "out"),
				os.DirFS(path.Join(exifFilePath, suit.path, "src")),
			); err != nil {
				t.Fatalf("failed to copy test files: %v", err)
			}

			// 実行
			tool, err := NewExifTool(fileStorage)
			if err != nil {
				t.Fatalf("failed to initialize ExifTool: %v", err)
			}
			if err := tool.Run(t.Context(), path.Join(exifFilePath, suit.path, "out")); err != nil {
				t.Fatalf("failed to run ExifTool: %v", err)
			}

			// 想定と一致するかチェック
			expectedFiles, err := fileStorage.ListFiles(t.Context(), path.Join(exifFilePath, suit.path, "expected"))
			if err != nil {
				t.Fatalf("failed to list expected files: %v", err)
			}
			actualFiles, err := fileStorage.ListFiles(t.Context(), path.Join(exifFilePath, suit.path, "out"))
			if err != nil {
				t.Fatalf("failed to list out files: %v", err)
			}
			if len(expectedFiles) != len(actualFiles) {
				t.Errorf("the number of out files is not equal to the number of expected files")
			}
			for _, filename := range actualFiles {
				actual, err := os.ReadFile(path.Join(exifFilePath, suit.path, "out", filename))
				if err != nil {
					t.Fatalf("failed to read actual file %s: %v", filename, err)
				}
				expected, err := os.ReadFile(path.Join(exifFilePath, suit.path, "expected", filename))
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
