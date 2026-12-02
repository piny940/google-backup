package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"google-backup/internal/domain"
)

const (
	exifTimeLayout = "2006:01:02 15:04:05"
	japanOffset    = "+09:00"
)

var (
	japanTime = time.FixedZone("Asia/Tokyo", 9*60*60)

	trivialErrors = []string{"RIFF format error"}
)

func wrapTrivialError(err error) error {
	if err != nil && slices.ContainsFunc(trivialErrors, func(s string) bool {
		return strings.Contains(err.Error(), s)
	}) {
		return fmt.Errorf("%w: %w", domain.ErrTrivialExif, err)
	}
	return err
}

var _ domain.ExifTool[*Photo] = (*ExifTool)(nil)

type ExifTool struct {
	cmd string
}

func NewExifTool() (*ExifTool, error) {
	path, err := exec.LookPath("exiftool")
	if err != nil {
		return nil, fmt.Errorf("find exiftool: %w", err)
	}
	return &ExifTool{cmd: path}, nil
}

var _ domain.Photo = (*Photo)(nil)

type Photo struct {
	fileType string
	isVideo  bool
	exifTags tagValues
}

func (p *Photo) FileType() string {
	return p.fileType
}

func (p *Photo) IsVideo() bool {
	return p.isVideo
}

func (e *ExifTool) Read(ctx context.Context, path string) (*Photo, error) {
	tags, err := e.readTags(ctx, path)
	if err != nil {
		return nil, err
	}
	fileType := strings.ToLower(tags.text("File:FileTypeExtension"))
	return &Photo{
		fileType: fileType,
		isVideo:  slices.Contains(domain.VideoExtensions, domain.CanonicalExtension(fileType)),
		exifTags: tags,
	}, nil
}

func (e *ExifTool) WriteMissing(ctx context.Context, path string, photo *Photo, meta domain.PhotoMeta) error {
	var b tagBuilder
	if photo.isVideo {
		b = videoTags(photo.exifTags, meta)
	} else {
		b = imageTags(photo.exifTags, meta)
	}
	if len(b.args) == 0 {
		return nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return wrapTrivialError(fmt.Errorf("resolve %s: %w", path, err))
	}
	args := append([]string{"-n", "-overwrite_original"}, b.args...)
	if _, err := e.exec(ctx, append(args, absPath)...); err != nil {
		return wrapTrivialError(err)
	}
	stored, err := e.readTags(ctx, path)
	if err != nil {
		return wrapTrivialError(fmt.Errorf("verify: %w", err))
	}
	for _, key := range b.keys {
		if !stored.has(key) {
			return wrapTrivialError(fmt.Errorf("verify: %s was not stored", key))
		}
	}
	return nil
}

func (e *ExifTool) readTags(ctx context.Context, path string) (tagValues, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", path, err)
	}
	out, execErr := e.exec(ctx, "-j", "-n", "-G0",
		"-File:FileTypeExtension", "-ExifTool:Error",
		"-EXIF:DateTimeOriginal", "-EXIF:OffsetTimeOriginal",
		"-EXIF:CreateDate", "-EXIF:OffsetTimeDigitized",
		"-EXIF:GPSLatitude", "-EXIF:GPSLatitudeRef",
		"-EXIF:GPSLongitude", "-EXIF:GPSLongitudeRef",
		"-EXIF:GPSAltitude", "-EXIF:GPSAltitudeRef",
		"-EXIF:ImageDescription",
		"-QuickTime:CreateDate", "-QuickTime:TrackCreateDate", "-QuickTime:MediaCreateDate",
		"-QuickTime:CreationDate", "-QuickTime:GPSCoordinates", "-QuickTime:Description",
		absPath)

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

func imageTags(current tagValues, meta domain.PhotoMeta) tagBuilder {
	var b tagBuilder
	if taken := meta.TakenAt; taken != nil {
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
	if geo := meta.Location; geo != nil &&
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
	if meta.Description != "" && !current.has("EXIF:ImageDescription") {
		b.add("EXIF:ImageDescription", meta.Description, "EXIF:ImageDescription")
	}
	return b
}

func videoTags(current tagValues, meta domain.PhotoMeta) tagBuilder {
	var b tagBuilder
	if taken := meta.TakenAt; taken != nil {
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
	if geo := meta.Location; geo != nil && !current.has("QuickTime:GPSCoordinates") {
		value := formatFloat(geo.Latitude) + " " + formatFloat(geo.Longitude) + " " + formatFloat(geo.Altitude)
		b.add("Keys:GPSCoordinates", value, "QuickTime:GPSCoordinates")
	}
	if meta.Description != "" && !current.has("QuickTime:Description") {
		b.add("Keys:Description", meta.Description, "QuickTime:Description")
	}
	return b
}

func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}
