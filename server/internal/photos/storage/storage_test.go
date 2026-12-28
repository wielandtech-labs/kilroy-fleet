// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// testStorage is what every storage must pass.
func testStorage(t *testing.T, s Storage) {
	ctx := t.Context()
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	key := Key{OrgID: uuid.New(), ObjectID: uuid.New()}
	others := []Key{{OrgID: key.OrgID, ObjectID: uuid.New()}, {OrgID: uuid.New(), ObjectID: key.ObjectID}}

	t.Run("nothing there", func(t *testing.T) {
		if _, err := s.Get(ctx, key); !errors.Is(err, ErrNotFound) {
			t.Errorf("get: error = %v, want ErrNotFound", err)
		}
		if err := s.Delete(ctx, key); err != nil {
			t.Errorf("delete: %v", err)
		}
	})

	content := bytes.Repeat([]byte{0, 0xFF, '\r', '\n', 1}, 2<<20) // 10 MiB
	t.Run("the same photo several times at once", func(t *testing.T) {
		var group sync.WaitGroup
		for range 4 {
			group.Go(func() {
				if err := s.Put(ctx, key, content); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		if got, err := s.Get(ctx, key); err != nil || !bytes.Equal(got, content) {
			t.Errorf("got %d bytes, %v; want the %d that were saved", len(got), err, len(content))
		}
	})

	t.Run("each key is separate", func(t *testing.T) {
		for _, other := range others {
			if _, err := s.Get(ctx, other); !errors.Is(err, ErrNotFound) {
				t.Errorf("get: error = %v, want ErrNotFound", err)
			}
			if err := s.Put(ctx, other, []byte("other")); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(ctx, key); !errors.Is(err, ErrNotFound) {
			t.Errorf("after deleting: error = %v, want ErrNotFound", err)
		}
		for _, other := range others {
			if got, err := s.Get(ctx, other); err != nil || string(got) != "other" {
				t.Errorf("got %q, %v", got, err)
			}
		}
	})
}

func TestDisk(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "data", "photos")
	s, err := NewDisk(folder)
	if err != nil {
		t.Fatal(err)
	}
	testStorage(t, s)

	if info, err := os.Stat(folder); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder has the mode %v, %v; want one that keeps other users out", info.Mode(), err)
	}
	err = filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && !strings.HasSuffix(path, ".jpg") {
			t.Errorf("%s is left over", path)
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}

// A crash can leave a file that was not finished. It must go with the photo.
func TestDiskDeletesUnfinishedFiles(t *testing.T) {
	s, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := Key{OrgID: uuid.New(), ObjectID: uuid.New()}
	if err := s.Put(t.Context(), key, []byte("photo")); err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(filepath.Dir(s.path(key)), key.ObjectID.String()+"-123.part")
	if err := os.WriteFile(left, []byte("pho"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(filepath.Dir(left)); err != nil || len(files) != 0 {
		t.Errorf("left over: %v, %v", files, err)
	}

	// A disk that is out of reach must not look like one where the photo is gone.
	if err := os.RemoveAll(s.folder); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), key); err == nil {
		t.Error("deleting without the photo folder worked")
	}
}
