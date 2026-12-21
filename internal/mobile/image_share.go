package mobile

import (
	"crypto/rand"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/document"
)

const (
	imageShareCache    = "sailry-image-shares-v1"
	imageShareMarker   = ".sailry-image-share"
	imageShareLifetime = time.Hour
)

// Only enter private directories, never a link named like one. Pin the
// directory for the single-component lookups and removals below.
func openShareDir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, document.ErrUnavailable
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if current, err := dir.Stat("."); err != nil || !os.SameFile(info, current) {
		dir.Close()
		return nil, document.ErrUnavailable
	}
	return dir, nil
}

// Share returns when the sheet opens, before the receiver has read the file.
// Install the ownership marker before moving in the original, retaining its
// extension for Android. The marker binds this exact name to this handoff.
func shareImage(path, name string, share func(mygo.ShareOptions) error) (string, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." || strings.EqualFold(name, imageShareMarker) {
		return "", document.ErrUnavailable
	}
	base := filepath.Dir(path)
	tmp, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer tmp.Close()
	if err = tmp.Mkdir(imageShareCache, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	cache, err := openShareDir(tmp, imageShareCache)
	if err != nil {
		return "", err
	}
	defer cache.Close()
	id := "share-" + rand.Text()
	if err = cache.Mkdir(id, 0700); err != nil {
		return "", err
	}
	dir, err := openShareDir(cache, id)
	if err != nil {
		cache.Remove(id)
		return "", err
	}
	defer dir.Close()
	rel := filepath.Join(imageShareCache, id, name)
	file := filepath.Join(base, rel)
	if err = dir.WriteFile(imageShareMarker, []byte(id+"/"+name), 0600); err == nil {
		err = tmp.Rename(filepath.Base(path), rel)
	}
	if err == nil {
		err = share(mygo.ShareOptions{Files: []string{file}})
	}
	if err != nil {
		dir.Remove(name)
		dir.Remove(imageShareMarker)
		cache.Remove(id)
		return "", err
	}
	// Start the full grace period after the sheet opens, not on download.
	now := time.Now()
	dir.Chtimes(".", now, now)
	time.AfterFunc(imageShareLifetime, func() { expireImageShares(base, id, time.Time{}) })
	return file, nil
}

// Startup recovers handoffs whose timers were lost when the OS killed the
// app. Never scan a desktop's shared temporary directory or legacy exports
// that have only a filename prefix and no ownership marker.
func cleanupImageShares() {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		expireImageShares(os.TempDir(), "", time.Now())
	}
}

func expireImageShares(base, only string, now time.Time) {
	// The platform temp path itself may be a link. Pin it just as shareImage
	// does, and continue to reject links for every component below it.
	tmp, err := os.OpenRoot(base)
	if err != nil {
		return
	}
	defer tmp.Close()
	cache, err := openShareDir(tmp, imageShareCache)
	if err != nil {
		return
	}
	defer cache.Close()
	if only != "" {
		// AfterFunc already waited the full monotonic lifetime for this ID.
		// Wall-clock rollback or rounded mtimes must not veto that timer.
		expireImageShare(cache, only, nil)
		return
	}
	cutoff := now.Add(-imageShareLifetime)
	entries, err := fs.ReadDir(cache.FS(), ".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			expireImageShare(cache, entry.Name(), &cutoff)
		}
	}
}

func expireImageShare(cache *os.Root, id string, cutoff *time.Time) {
	token, ok := strings.CutPrefix(id, "share-")
	if !ok || len(token) < 26 || strings.Trim(token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return
	}
	dir, err := openShareDir(cache, id)
	if err != nil {
		return
	}
	defer dir.Close()
	marker, err := dir.Lstat(imageShareMarker)
	if err != nil || !marker.Mode().IsRegular() || marker.Size() > 1024 {
		return
	}
	if cutoff != nil {
		info, err := dir.Stat(".")
		if err != nil || info.ModTime().After(*cutoff) || marker.ModTime().After(*cutoff) {
			return
		}
	}
	data, err := dir.ReadFile(imageShareMarker)
	if err != nil {
		return
	}
	name, ok := strings.CutPrefix(string(data), id+"/")
	if !ok || !filepath.IsLocal(name) || filepath.Base(name) != name || strings.EqualFold(name, imageShareMarker) {
		return
	}
	file, err := dir.Lstat(name)
	// SaveCopy closes the export before the marker is created. A newer
	// payload is not the original we handed off, even if the name matches.
	if err != nil || !file.Mode().IsRegular() || file.ModTime().After(marker.ModTime()) {
		return
	}
	// Never recurse, even inside a marked directory. If its layout changed,
	// leave it untouched rather than guessing which entries still belong to us.
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil || len(entries) != 2 {
		return
	}
	if dir.Remove(name) == nil && dir.Remove(imageShareMarker) == nil {
		cache.Remove(id)
	}
}
