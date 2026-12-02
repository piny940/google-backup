package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"google-backup/internal/domain"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

var _ domain.TakeoutStorage = (*GoogleDriveClient)(nil)

const (
	driveRootID      = "root"
	driveFolderMime  = "application/vnd.google-apps.folder"
	driveMaxPageSize = 1000
)

type GoogleDriveClient struct {
	service *drive.Service
}

func NewGoogleDriveClient(ctx context.Context) (*GoogleDriveClient, error) {
	service, err := drive.NewService(ctx, option.WithScopes(drive.DriveScope))
	if err != nil {
		return nil, fmt.Errorf("create Google Drive service: %w", err)
	}
	return &GoogleDriveClient{service: service}, nil
}

func (c *GoogleDriveClient) ListFiles(ctx context.Context, dir string) ([]string, error) {
	id, err := c.resolve(ctx, dir, true)
	if err != nil {
		return nil, err
	}
	q := fmt.Sprintf("'%s' in parents and trashed = false and mimeType != '%s'",
		escapeDriveQuery(id), driveFolderMime)
	var names []string
	err = c.service.Files.List().
		Q(q).
		Fields("nextPageToken, files(name)").
		PageSize(driveMaxPageSize).
		Pages(ctx, func(list *drive.FileList) error {
			for _, f := range list.Files {
				names = append(names, f.Name)
			}
			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("list files in %s: %w", dir, err)
	}
	return names, nil
}

func (c *GoogleDriveClient) Download(ctx context.Context, filename string, w io.Writer) error {
	id, err := c.resolve(ctx, filename, false)
	if err != nil {
		return err
	}
	res, err := c.service.Files.Get(id).Context(ctx).Download()
	if err != nil {
		return fmt.Errorf("download %s: %w", filename, err)
	}
	defer res.Body.Close()
	if _, err := io.Copy(w, res.Body); err != nil {
		return fmt.Errorf("download %s: %w", filename, err)
	}
	return nil
}

func (c *GoogleDriveClient) Remove(ctx context.Context, filename string) error {
	id, err := c.resolve(ctx, filename, false)
	if err != nil {
		return err
	}
	_, err = c.service.Files.Update(id, &drive.File{Trashed: true}).Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("move %s to trash: %w", filename, err)
	}
	return nil
}

func (c *GoogleDriveClient) resolve(ctx context.Context, p string, wantFolder bool) (string, error) {
	cleaned := strings.Trim(path.Clean("/"+p), "/")
	if cleaned == "" {
		if !wantFolder {
			return "", fmt.Errorf("resolve %q: root is not a file", p)
		}
		return driveRootID, nil
	}

	parts := strings.Split(cleaned, "/")
	id := driveRootID
	for i, name := range parts {
		isLast := i == len(parts)-1
		q := fmt.Sprintf("'%s' in parents and name = '%s' and trashed = false",
			escapeDriveQuery(id), escapeDriveQuery(name))
		switch {
		case !isLast || wantFolder:
			q += fmt.Sprintf(" and mimeType = '%s'", driveFolderMime)
		default:
			q += fmt.Sprintf(" and mimeType != '%s'", driveFolderMime)
		}

		list, err := c.service.Files.List().
			Q(q).
			Fields("files(id)").
			PageSize(2).
			Context(ctx).
			Do()
		if err != nil {
			return "", fmt.Errorf("resolve %q: %w", p, err)
		}
		switch len(list.Files) {
		case 0:
			return "", fmt.Errorf("resolve %q: %w", p, fs.ErrNotExist)
		case 1:
			id = list.Files[0].Id
		default:
			return "", fmt.Errorf("resolve %q: %w", p, errDriveAmbiguousPath)
		}
	}
	return id, nil
}

var errDriveAmbiguousPath = errors.New("multiple files have the same name")

func escapeDriveQuery(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s)
}
