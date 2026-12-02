package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"google-backup/internal/domain"
)

const (
	supplementalSuffix = ".supplemental-metadata"
	minTruncatedLength = 45
)

var (
	editedSuffixes = []string{"-edited", "-編集済み"}

	indexPattern = regexp.MustCompile(`^(.*)\((\d+)\)$`)
)

type IMeta2Exif interface {
	Run(ctx context.Context, dir string) error
}

type Meta2ExifUsecase[P domain.Photo] struct {
	ExifTool          domain.ExifTool[P]
	FileStorage       domain.FileStorage
	SkipTrivialErrors bool
}

func NewMeta2ExifUsecase[P domain.Photo](
	exifTool domain.ExifTool[P],
	fileStorage domain.FileStorage,
	skipTrivialErrors bool,
) *Meta2ExifUsecase[P] {
	return &Meta2ExifUsecase[P]{
		ExifTool:          exifTool,
		FileStorage:       fileStorage,
		SkipTrivialErrors: skipTrivialErrors,
	}
}

func (u *Meta2ExifUsecase[P]) Run(ctx context.Context, dir string) error {
	names, err := u.FileStorage.ListFiles(ctx, dir)
	if err != nil {
		return fmt.Errorf("list %s: %w", dir, err)
	}
	matched, unmatched, err := matchSidecars(names)
	if err != nil {
		return fmt.Errorf("match metadata in %s: %w", dir, err)
	}

	for _, name := range slices.Sorted(maps.Keys(matched)) {
		sidecar := filepath.Join(dir, name)
		var media []string
		for _, m := range matched[name] {
			media = append(media, filepath.Join(dir, m))
		}
		if err := u.embedSidecar(ctx, sidecar, media); err != nil {
			return fmt.Errorf("embed %s: %w", sidecar, err)
		}
	}
	for _, name := range unmatched {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := u.FileStorage.Remove(filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("delete metadata: %w", err)
		}
	}
	return nil
}

func (u *Meta2ExifUsecase[P]) embedSidecar(ctx context.Context, sidecar string, media []string) error {
	meta, err := u.readTakeoutMeta(sidecar)
	if err != nil {
		return err
	}
	keep := false
	for _, path := range media {
		if err := ctx.Err(); err != nil {
			return err
		}
		written, err := u.embed(ctx, path, meta)
		if err != nil {
			return fmt.Errorf("write metadata to %s: %w", path, err)
		}
		if !written {
			keep = true
		}
	}
	if keep {
		return nil
	}
	if err := u.FileStorage.Remove(sidecar); err != nil {
		return fmt.Errorf("delete metadata: %w", err)
	}
	return nil
}

func (u *Meta2ExifUsecase[P]) embed(ctx context.Context, path string, meta domain.PhotoMeta) (written bool, err error) {
	photo, err := u.ExifTool.Read(ctx, path)
	if err != nil {
		return false, err
	}
	actualExt := photo.FileType()
	ext := domain.CanonicalExtension(actualExt)
	if !photo.IsVideo() && !slices.Contains(domain.ImageExtensions, ext) {
		return false, nil
	}

	if domain.CanonicalExtension(strings.TrimPrefix(filepath.Ext(path), ".")) != ext {
		renamed, renameErr := u.renameExtension(path, actualExt)
		if renameErr != nil {
			return false, renameErr
		}
		original := path
		path = renamed
		defer func() {
			if err != nil || !written {
				// エラー時はファイル名を元に戻す
				err = errors.Join(err, u.FileStorage.Rename(renamed, original))
			}
		}()
	}

	err = u.ExifTool.WriteMissing(ctx, path, photo, meta)
	if u.SkipTrivialErrors && errors.Is(err, domain.ErrTrivialExif) {
		slog.Warn(fmt.Sprintf("error occurred, skipping: %v", err))
		return false, nil
	}
	return err == nil, err
}

func (u *Meta2ExifUsecase[P]) renameExtension(path, ext string) (string, error) {
	stem := strings.TrimSuffix(path, filepath.Ext(path))
	for i := 0; ; i++ {
		candidate := stem + "." + ext
		if i > 0 {
			candidate = fmt.Sprintf("%s_%d.%s", stem, i, ext)
		}
		exists, err := u.FileStorage.Exists(candidate)
		if err != nil {
			return "", fmt.Errorf("check %s: %w", candidate, err)
		}
		if exists {
			continue
		}
		if err := u.FileStorage.Rename(path, candidate); err != nil {
			return "", fmt.Errorf("correct extension: %w", err)
		}
		return candidate, nil
	}
}

type takeoutGeo struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Altitude  float64 `json:"altitude"`
}

type takeoutMeta struct {
	Description    string `json:"description"`
	PhotoTakenTime struct {
		Timestamp string `json:"timestamp"`
	} `json:"photoTakenTime"`
	GeoData     takeoutGeo `json:"geoData"`
	GeoDataExif takeoutGeo `json:"geoDataExif"`
}

func (u *Meta2ExifUsecase[P]) readTakeoutMeta(path string) (domain.PhotoMeta, error) {
	data, err := u.FileStorage.ReadFile(path)
	if err != nil {
		return domain.PhotoMeta{}, fmt.Errorf("read metadata: %w", err)
	}
	var raw takeoutMeta
	if err := json.Unmarshal(data, &raw); err != nil {
		return domain.PhotoMeta{}, fmt.Errorf("parse metadata: %w", err)
	}
	meta := domain.PhotoMeta{Description: strings.TrimSpace(raw.Description)}
	if ts := raw.PhotoTakenTime.Timestamp; ts != "" {
		unix, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			return domain.PhotoMeta{}, fmt.Errorf("parse photoTakenTime: %w", err)
		}
		if unix != 0 {
			taken := time.Unix(unix, 0)
			meta.TakenAt = &taken
		}
	}
	for _, geo := range []takeoutGeo{raw.GeoDataExif, raw.GeoData} {
		if geo.Latitude != 0 || geo.Longitude != 0 {
			meta.Location = &domain.Geo{Latitude: geo.Latitude, Longitude: geo.Longitude, Altitude: geo.Altitude}
			break
		}
	}
	return meta, nil
}

type sidecarKey struct {
	base  string
	index string
}

func matchSidecars(names []string) (map[string][]string, []string, error) {
	var sidecars, media []string
	for _, name := range names {
		if strings.EqualFold(filepath.Ext(name), ".json") {
			sidecars = append(sidecars, name)
		} else {
			media = append(media, name)
		}
	}

	index := map[sidecarKey]string{}
	for _, name := range sidecars {
		stem := name[:len(name)-len(".json")]
		for _, key := range sidecarKeys(stem) {
			if _, ok := index[key]; !ok {
				index[key] = name
			}
		}
	}

	matched := map[string][]string{}
	truncated := map[string]bool{}
	for _, name := range media {
		if sidecar, byPrefix, ok := findSidecar(index, name); ok {
			matched[sidecar] = append(matched[sidecar], name)
			truncated[sidecar] = truncated[sidecar] || byPrefix
		}
	}

	for sidecar, files := range matched {
		if !truncated[sidecar] {
			continue
		}
		for _, name := range files[1:] {
			if pairKey(name) != pairKey(files[0]) {
				return nil, nil, fmt.Errorf("%s is ambiguous: it fits both %s and %s", sidecar, files[0], name)
			}
		}
	}

	var unmatched []string
	for _, name := range sidecars {
		if _, ok := matched[name]; !ok {
			unmatched = append(unmatched, name)
		}
	}
	return matched, unmatched, nil
}

func sidecarKeys(stem string) []sidecarKey {
	keys := []sidecarKey{{base: stem}}
	if m := indexPattern.FindStringSubmatch(stem); m != nil {
		keys = append(keys, sidecarKey{m[1], m[2]})
	} else if i := strings.LastIndex(stem, ")."); i >= 0 && strings.HasPrefix(supplementalSuffix, stem[i+1:]) {
		if m := indexPattern.FindStringSubmatch(stem[:i+1]); m != nil {
			keys = append(keys, sidecarKey{m[1] + stem[i+1:], m[2]})
		}
	}
	return keys
}

func findSidecar(index map[sidecarKey]string, name string) (sidecar string, byPrefix, ok bool) {
	if sidecar, byPrefix, ok = lookup(index, name); ok {
		return sidecar, byPrefix, true
	}
	original, isEdited := trimEdited(name)
	if isEdited {
		if sidecar, byPrefix, ok = lookup(index, original); ok {
			return sidecar, byPrefix, true
		}
	}
	ext := filepath.Ext(original)
	isVideo := slices.Contains(domain.VideoExtensions, domain.CanonicalExtension(strings.TrimPrefix(ext, ".")))
	if !isEdited && !isVideo {
		return "", false, false
	}
	found := map[string]bool{}
	for _, imageExt := range imageExtensionVariants() {
		if s, p, ok := lookup(index, strings.TrimSuffix(original, ext)+"."+imageExt); ok {
			found[s] = true
			sidecar, byPrefix = s, byPrefix || p
		}
	}
	if len(found) != 1 {
		return "", false, false
	}
	return sidecar, byPrefix, true
}

func imageExtensionVariants() []string {
	var exts []string
	for _, ext := range domain.ImageExtensions {
		exts = append(exts, ext, strings.ToUpper(ext))
	}
	for alias, canonical := range domain.ExtensionAliases {
		if slices.Contains(domain.ImageExtensions, canonical) {
			exts = append(exts, alias, strings.ToUpper(alias))
		}
	}
	return exts
}

func lookup(index map[sidecarKey]string, name string) (sidecar string, byPrefix, ok bool) {
	keys := []sidecarKey{{base: name}}
	stem, number, ext := splitIndex(name)
	if number != "" {
		keys = append(keys, sidecarKey{stem + ext, number})
	}
	for _, key := range keys {
		for n := range len(supplementalSuffix) + 1 {
			if s, ok := index[sidecarKey{key.base + supplementalSuffix[:n], key.index}]; ok {
				return s, false, true
			}
		}
	}
	for _, key := range keys {
		for n := len(key.base) - 1; n >= minTruncatedLength; n-- {
			if s, ok := index[sidecarKey{key.base[:n], key.index}]; ok {
				return s, true, true
			}
		}
	}
	return "", false, false
}

func splitIndex(name string) (stem, number, ext string) {
	ext = filepath.Ext(name)
	stem = strings.TrimSuffix(name, ext)
	if m := indexPattern.FindStringSubmatch(stem); m != nil {
		return m[1], m[2], ext
	}
	return stem, "", ext
}

func trimEdited(name string) (string, bool) {
	stem, number, ext := splitIndex(name)
	for _, suffix := range editedSuffixes {
		if original, ok := strings.CutSuffix(stem, suffix); ok {
			if number != "" {
				original += "(" + number + ")"
			}
			return original + ext, true
		}
	}
	return name, false
}

func pairKey(name string) string {
	original, _ := trimEdited(name)
	return strings.TrimSuffix(original, filepath.Ext(original))
}
