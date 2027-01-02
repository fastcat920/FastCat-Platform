package control

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"fastcat.local/platform/internal/media"
)

var avatarFilename = regexp.MustCompile(`^[0-9a-f]{32}\.webp$`)
var errAvatarArchive = errors.New("invalid or incomplete FCBoard avatar archive")

// Never fetch arbitrary URLs from a dump or extract the archive to disk.
// The filename must come from the same user's backup, not from a submitted ID.
func (x *FCBoardSnapshot) attachAvatars(raw []byte) error {
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(archive.File) > 100000 {
		return errAvatarArchive
	}
	files := make(map[string]*zip.File)
	for _, f := range archive.File {
		name := path.Base(f.Name)
		if !avatarFilename.MatchString(name) || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if files[name] != nil || !f.Mode().IsRegular() || !fs.ValidPath(f.Name) ||
			strings.Contains(f.Name, "\\") || f.UncompressedSize64 > 512<<10 {
			return errAvatarArchive
		}
		files[name] = f
	}
	remaining := int64(128 << 20)
	for i := range x.Users {
		u := &x.Users[i]
		if u.Deleted != 0 || u.AvatarPath == "" {
			continue
		}
		f := files[u.AvatarPath]
		if f == nil || remaining < int64(f.UncompressedSize64) {
			return errAvatarArchive
		}
		delete(files, u.AvatarPath)
		r, err := f.Open()
		if err != nil {
			return errAvatarArchive
		}
		b, err := io.ReadAll(io.LimitReader(r, (512<<10)+1))
		r.Close()
		if err != nil || len(b) > 512<<10 {
			return errAvatarArchive
		}
		u.avatar, err = media.FCBoardAvatar(b)
		if err != nil {
			return errAvatarArchive
		}
		remaining -= int64(len(b) + len(u.avatar))
		if remaining < 0 {
			return errAvatarArchive
		}
	}
	return nil
}
