package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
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
	exifTimeLayout     = "2006:01:02 15:04:05"
	japanOffset        = "+09:00"
)

var (
	japanTime = time.FixedZone("Asia/Tokyo", 9*60*60)

	editedSuffixes = []string{"-edited", "-編集済み"}

	imageExtensions = []string{
		"jpg", "png", "heic", "avif", "webp", "tif", "jxl", "psd", "dng", "cr2",
		"cr3", "nef", "nrw", "arw", "orf", "raf", "rw2", "pef", "srw",
	}
	videoExtensions = []string{"mp4", "mov", "3gp", "3g2"}

	extensionAliases = map[string]string{
		"jpeg": "jpg", "jpe": "jpg", "mpo": "jpg",
		"tiff": "tif",
		"heif": "heic", "hif": "heic", "heics": "heic", "heifs": "heic",
		"m4v": "mp4",
		"qt":  "mov", "3gpp": "3gp", "3gp2": "3g2",
	}

	indexPattern = regexp.MustCompile(`^(.*)\((\d+)\)$`)
)

var _ domain.Meta2Exif = (*ExifTool)(nil)

type ExifTool struct {
	LocalPath string

	cmd string
}

func NewExifTool(localPath string) (*ExifTool, error) {
	path, err := exec.LookPath("exiftool")
	if err != nil {
		return nil, fmt.Errorf("find exiftool: %w", err)
	}
	return &ExifTool{LocalPath: localPath, cmd: path}, nil
}

func (e *ExifTool) Run(ctx context.Context, dir string) error {
	root, err := filepath.Abs(filepath.Join(e.LocalPath, dir))
	if err != nil {
		return fmt.Errorf("resolve %s: %w", dir, err)
	}
	names, err := listFiles(root)
	if err != nil {
		return fmt.Errorf("list %s: %w", root, err)
	}
	matched, unmatched, err := matchSidecars(names)
	if err != nil {
		return fmt.Errorf("match metadata in %s: %w", root, err)
	}

	for _, name := range slices.Sorted(maps.Keys(matched)) {
		sidecar := filepath.Join(root, name)
		var media []string
		for _, m := range matched[name] {
			media = append(media, filepath.Join(root, m))
		}
		if err := e.embedSidecar(ctx, sidecar, media); err != nil {
			return fmt.Errorf("embed %s: %w", sidecar, err)
		}
	}
	for _, name := range unmatched {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			return fmt.Errorf("delete metadata: %w", err)
		}
	}
	return nil
}

func listFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func (e *ExifTool) embedSidecar(ctx context.Context, sidecar string, media []string) error {
	meta, err := readTakeoutMeta(sidecar)
	if err != nil {
		return err
	}
	keep := false
	for _, path := range media {
		if err := ctx.Err(); err != nil {
			return err
		}
		written, err := e.embed(ctx, path, meta)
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
	if err := os.Remove(sidecar); err != nil {
		return fmt.Errorf("delete metadata: %w", err)
	}
	return nil
}

func (e *ExifTool) embed(ctx context.Context, path string, meta *takeoutMeta) (written bool, err error) {
	current, err := e.read(ctx, path)
	if err != nil {
		return false, err
	}
	actualExt := strings.ToLower(current.text("File:FileTypeExtension"))
	ext := canonicalExtension(actualExt)
	isVideo := slices.Contains(videoExtensions, ext)
	if !isVideo && !slices.Contains(imageExtensions, ext) {
		return false, nil
	}

	if canonicalExtension(strings.TrimPrefix(filepath.Ext(path), ".")) != ext {
		renamed, renameErr := renameExtension(path, actualExt)
		if renameErr != nil {
			return false, renameErr
		}
		original := path
		path = renamed
		defer func() {
			if err != nil {
				err = errors.Join(err, os.Rename(renamed, original))
			}
		}()
	}

	err = e.writeMissing(ctx, path, current, meta, isVideo)
	return err == nil, err
}

func (e *ExifTool) writeMissing(ctx context.Context, path string, current tagValues, meta *takeoutMeta, isVideo bool) error {
	var b tagBuilder
	if isVideo {
		b = videoTags(current, meta)
	} else {
		b = imageTags(current, meta)
	}
	if len(b.args) == 0 {
		return nil
	}
	args := append([]string{"-n", "-overwrite_original"}, b.args...)
	if _, err := e.exec(ctx, append(args, path)...); err != nil {
		return err
	}
	stored, err := e.read(ctx, path)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	for _, key := range b.keys {
		if !stored.has(key) {
			return fmt.Errorf("verify: %s was not stored", key)
		}
	}
	return nil
}

func (e *ExifTool) read(ctx context.Context, path string) (tagValues, error) {
	out, execErr := e.exec(ctx, "-j", "-n", "-G0",
		"-File:FileTypeExtension", "-ExifTool:Error",
		"-EXIF:DateTimeOriginal", "-EXIF:OffsetTimeOriginal",
		"-EXIF:CreateDate", "-EXIF:OffsetTimeDigitized",
		"-EXIF:GPSLatitude", "-EXIF:GPSLatitudeRef",
		"-EXIF:GPSLongitude", "-EXIF:GPSLongitudeRef",
		"-EXIF:GPSAltitude", "-EXIF:GPSAltitudeRef",
		"-EXIF:ImageDescription", "-XMP-dc:Description",
		"-XMP-iptcExt:PersonInImage", "-XMP-xmp:Rating",
		"-QuickTime:CreateDate", "-QuickTime:TrackCreateDate", "-QuickTime:MediaCreateDate",
		"-QuickTime:CreationDate", "-QuickTime:GPSCoordinates", "-QuickTime:Description",
		path)

	var files []tagValues
	if err := json.Unmarshal(out, &files); err != nil || len(files) != 1 {
		return nil, fmt.Errorf("read tags: %w", errors.Join(execErr, err))
	}
	if msg := files[0].text("ExifTool:Error"); msg != "" && msg != "Unknown file type" {
		return nil, fmt.Errorf("read tags: %s", msg)
	}
	if execErr != nil && files[0].text("ExifTool:Error") == "" {
		return nil, fmt.Errorf("read tags: %w", execErr)
	}
	return files[0], nil
}

func (e *ExifTool) exec(ctx context.Context, args ...string) ([]byte, error) {
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, e.cmd, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return out, fmt.Errorf("exiftool: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

type tagValues map[string]any

func (t tagValues) text(key string) string {
	v, ok := t[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func (t tagValues) has(key string) bool {
	s := t.text(key)
	return s != "" && !strings.HasPrefix(s, "0000:00:00")
}

func (t tagValues) hasDate(key string) bool {
	return t.has(key) && strings.ContainsAny(t.text(key), "0123456789")
}

type tagBuilder struct {
	args []string
	keys []string
}

func (b *tagBuilder) add(tag, value, key string) {
	b.args = append(b.args, "-"+tag+"="+value)
	b.keys = append(b.keys, key)
}

func (b *tagBuilder) addCommon(current tagValues, meta *takeoutMeta) {
	if meta.description() != "" && !current.has("XMP:Description") {
		b.add("XMP-dc:Description", meta.description(), "XMP:Description")
	}
	if !current.has("XMP:PersonInImage") {
		for _, p := range meta.People {
			if name := strings.TrimSpace(p.Name); name != "" {
				b.add("XMP-iptcExt:PersonInImage", name, "XMP:PersonInImage")
			}
		}
	}
	if meta.Favorited && !current.has("XMP:Rating") {
		b.add("XMP-xmp:Rating", "5", "XMP:Rating")
	}
}

func imageTags(current tagValues, meta *takeoutMeta) tagBuilder {
	var b tagBuilder
	if taken, ok := meta.takenAt(); ok {
		local := taken.In(japanTime).Format(exifTimeLayout)
		if !current.hasDate("EXIF:DateTimeOriginal") {
			b.add("EXIF:DateTimeOriginal", local, "EXIF:DateTimeOriginal")
			b.add("EXIF:OffsetTimeOriginal", japanOffset, "EXIF:OffsetTimeOriginal")
		}
		if !current.hasDate("EXIF:CreateDate") {
			b.add("EXIF:CreateDate", local, "EXIF:CreateDate")
			b.add("EXIF:OffsetTimeDigitized", japanOffset, "EXIF:OffsetTimeDigitized")
		}
	}
	if geo, ok := meta.location(); ok &&
		!current.has("EXIF:GPSLatitude") && !current.has("EXIF:GPSLongitude") && !current.has("EXIF:GPSAltitude") {
		latRef, lonRef, altRef := "N", "E", "0"
		if geo.Latitude < 0 {
			latRef = "S"
		}
		if geo.Longitude < 0 {
			lonRef = "W"
		}
		if geo.Altitude < 0 {
			altRef = "1"
		}
		b.add("EXIF:GPSLatitude", formatFloat(math.Abs(geo.Latitude)), "EXIF:GPSLatitude")
		b.add("EXIF:GPSLatitudeRef", latRef, "EXIF:GPSLatitudeRef")
		b.add("EXIF:GPSLongitude", formatFloat(math.Abs(geo.Longitude)), "EXIF:GPSLongitude")
		b.add("EXIF:GPSLongitudeRef", lonRef, "EXIF:GPSLongitudeRef")
		b.add("EXIF:GPSAltitude", formatFloat(math.Abs(geo.Altitude)), "EXIF:GPSAltitude")
		b.add("EXIF:GPSAltitudeRef", altRef, "EXIF:GPSAltitudeRef")
	}
	if meta.description() != "" && !current.has("EXIF:ImageDescription") {
		b.add("EXIF:ImageDescription", meta.description(), "EXIF:ImageDescription")
	}
	b.addCommon(current, meta)
	return b
}

func videoTags(current tagValues, meta *takeoutMeta) tagBuilder {
	var b tagBuilder
	if taken, ok := meta.takenAt(); ok {
		utc := taken.UTC().Format(exifTimeLayout)
		for _, name := range []string{"CreateDate", "TrackCreateDate", "MediaCreateDate"} {
			if !current.hasDate("QuickTime:" + name) {
				b.add("QuickTime:"+name, utc, "QuickTime:"+name)
			}
		}
		if !current.hasDate("QuickTime:CreationDate") {
			b.add("Keys:CreationDate", taken.In(japanTime).Format(exifTimeLayout)+japanOffset, "QuickTime:CreationDate")
		}
	}
	if geo, ok := meta.location(); ok && !current.has("QuickTime:GPSCoordinates") {
		value := formatFloat(geo.Latitude) + " " + formatFloat(geo.Longitude) + " " + formatFloat(geo.Altitude)
		b.add("Keys:GPSCoordinates", value, "QuickTime:GPSCoordinates")
	}
	if meta.description() != "" && !current.has("QuickTime:Description") {
		b.add("Keys:Description", meta.description(), "QuickTime:Description")
	}
	b.addCommon(current, meta)
	return b
}

func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func canonicalExtension(ext string) string {
	ext = strings.ToLower(ext)
	if canonical, ok := extensionAliases[ext]; ok {
		return canonical
	}
	return ext
}

func renameExtension(path, ext string) (string, error) {
	stem := strings.TrimSuffix(path, filepath.Ext(path))
	for i := 0; ; i++ {
		candidate := stem + "." + ext
		if i > 0 {
			candidate = fmt.Sprintf("%s_%d.%s", stem, i, ext)
		}
		_, err := os.Lstat(candidate)
		if err == nil {
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("check %s: %w", candidate, err)
		}
		if err := os.Rename(path, candidate); err != nil {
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
	People      []struct {
		Name string `json:"name"`
	} `json:"people"`
	Favorited bool `json:"favorited"`

	takenUnix int64
}

func readTakeoutMeta(path string) (*takeoutMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read metadata: %w", err)
	}
	var meta takeoutMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parse metadata: %w", err)
	}
	if ts := meta.PhotoTakenTime.Timestamp; ts != "" {
		if meta.takenUnix, err = strconv.ParseInt(ts, 10, 64); err != nil {
			return nil, fmt.Errorf("parse photoTakenTime: %w", err)
		}
	}
	return &meta, nil
}

func (m *takeoutMeta) takenAt() (time.Time, bool) {
	return time.Unix(m.takenUnix, 0), m.takenUnix != 0
}

func (m *takeoutMeta) location() (takeoutGeo, bool) {
	for _, geo := range []takeoutGeo{m.GeoDataExif, m.GeoData} {
		if geo.Latitude != 0 || geo.Longitude != 0 {
			return geo, true
		}
	}
	return takeoutGeo{}, false
}

func (m *takeoutMeta) description() string {
	return strings.TrimSpace(m.Description)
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
	isVideo := slices.Contains(videoExtensions, canonicalExtension(strings.TrimPrefix(ext, ".")))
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
	for _, ext := range imageExtensions {
		exts = append(exts, ext, strings.ToUpper(ext))
	}
	for alias, canonical := range extensionAliases {
		if slices.Contains(imageExtensions, canonical) {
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
