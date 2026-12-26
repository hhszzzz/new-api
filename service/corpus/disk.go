package corpus

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type diskBudget struct {
	dir string
	max int64
}

// Check the live directories before each append or new artifact. Uploaders may
// remove or move packs while the worker runs, so an in-memory counter alone
// would eventually become incorrect. Symlinks are refused throughout storage.
func (d diskBudget) check(extra int64) error {
	var used int64
	for _, name := range []string{"spool", "ready", "hot"} {
		err := filepath.WalkDir(filepath.Join(d.dir, name), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("corpus storage contains a symlink")
			}
			if entry.IsDir() {
				return nil
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("corpus storage contains a non-regular file")
			}
			if info.Size() > d.max-used {
				return ErrDiskFull
			}
			used += info.Size()
			return nil
		})
		if err != nil {
			return err
		}
	}
	if extra < 0 || extra > d.max-used {
		return ErrDiskFull
	}
	return nil
}

func (d diskBudget) writeFile(path string, data []byte) error {
	if err := d.check(int64(len(data))); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".corpus-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func syncDirectory(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func ensureDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("corpus path must be a directory")
	}
	return nil
}

// PruneHot removes only expired hot packs and their sidecars. Ready packs are
// retained until the uploader acknowledges them by moving or removing them.
func (s *Spooler) pruneHot(now time.Time) error {
	path := filepath.Join(s.cfg.Dir, "hot")
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		packName := name
		if base, ok := strings.CutSuffix(name, ".meta.json"); ok {
			packName = base + ".tar"
		}
		if !validPackName(packName) || entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if now.Sub(info.ModTime()) < s.cfg.HotRetention {
			continue
		}
		if err := os.Remove(filepath.Join(path, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
