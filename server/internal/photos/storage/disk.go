// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Disk keeps photos in a folder, with one folder in it for each org.
type Disk struct{ folder string }

var _ Storage = Disk{}

// NewDisk returns a storage in a folder, which it creates if necessary.
func NewDisk(folder string) (Disk, error) {
	folder, err := filepath.Abs(folder)
	if err != nil {
		return Disk{}, err
	}
	// Photos are private, so no other user of the computer may read them.
	return Disk{folder: folder}, os.MkdirAll(folder, 0o700)
}

// Put writes to a second file first, so that a crash never leaves half a photo.
func (d Disk) Put(_ context.Context, key Key, content []byte) (err error) {
	name := d.path(key)
	folder := filepath.Dir(name)
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	// Even if the folder was there: whoever created it may not have got this far.
	if err := syncFolder(d.folder); err != nil {
		return err
	}
	file, err := os.CreateTemp(folder, key.ObjectID.String()+"-*.part")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}
	}()
	if _, err := file.Write(content); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), name); err != nil {
		return err
	}
	return syncFolder(folder)
}

// Get reads a photo.
func (d Disk) Get(_ context.Context, key Key) ([]byte, error) {
	content, err := os.ReadFile(d.path(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return content, err
}

// Delete removes a photo, and what a crash may have left of earlier tries to save it.
func (d Disk) Delete(_ context.Context, key Key) error {
	folder := filepath.Dir(d.path(key))
	files, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		_, err = os.Stat(d.folder) // if that is gone too, the photo may only be out of reach
	}
	if err != nil {
		return err
	}
	for _, file := range files {
		name := file.Name()
		if !strings.HasPrefix(name, key.ObjectID.String()) {
			continue
		}
		if err := os.Remove(filepath.Join(folder, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Check creates a file and removes it.
func (d Disk) Check(context.Context) error {
	file, err := os.CreateTemp(d.folder, "check-*")
	if err == nil {
		err = errors.Join(file.Close(), os.Remove(file.Name()))
	}
	if err != nil {
		return fmt.Errorf("the photo folder cannot be used: %w", err)
	}
	return nil
}

func (d Disk) path(key Key) string {
	return filepath.Join(d.folder, filepath.FromSlash(key.name()))
}

// syncFolder makes a new name in a folder survive a power cut.
func syncFolder(folder string) error {
	f, err := os.Open(folder) //nolint:gosec // the operator chooses the folder
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
