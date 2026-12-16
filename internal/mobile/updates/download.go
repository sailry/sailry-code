package updates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/product"
)

var errVerification = errors.New("invalid Android update")

// Only the official release supplies the digest, including for mirrored bytes.
func (a asset) filename() string {
	digest, ok := strings.CutPrefix(a.Digest, "sha256:")
	if !ok || len(digest) != sha256.Size*2 || a.Size <= 0 || a.Size > 256<<20 {
		return ""
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return ""
	}
	return strings.ToLower(digest) + ".apk"
}

type progress struct {
	bytes    int64
	fallback bool
}

func download(ctx context.Context, transport http.RoundTripper, dir string, a asset, accelerated bool, report func(progress)) error {
	name := a.filename()
	if name == "" || !filepath.IsAbs(dir) {
		return errVerification
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// The installer reads the verified file after the view closes. Keep it until
	// the next update and remove interrupted downloads left by a process exit.
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.Name() == name {
			continue
		}
		if strings.HasSuffix(entry.Name(), ".apk") {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
		if strings.HasSuffix(entry.Name(), ".part") {
			if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}
	var mirrors []string
	if accelerated {
		mirrors = strings.Fields(product.Desktop().Release.GitHubMirrors)
	}
	for _, mirror := range append(mirrors, "") {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := progress{fallback: accelerated && mirror == ""}
		report(p)
		err := fetch(ctx, transport, dir, a, mirror, func(n int64) { p.bytes = n; report(p) })
		// Do not silently repeat a large transfer or retry an integrity failure.
		if err == nil || mirror == "" || p.bytes > 0 || errors.Is(err, errVerification) {
			return err
		}
	}
	return errVerification
}

func fetch(parent context.Context, transport http.RoundTripper, dir string, a asset, mirror string, report func(int64)) error {
	address := a.URL
	if mirror != "" {
		address = "https://" + mirror + "/" + address
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	idle := time.AfterFunc(12*time.Second, cancel)
	defer idle.Stop()
	client := http.Client{Transport: transport, Timeout: 10 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		host := r.URL.Host
		if len(via) > 5 || r.URL.Scheme != "https" || r.URL.User != nil || (host != "github.com" && host != "release-assets.githubusercontent.com" && host != "objects.githubusercontent.com" && host != mirror) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || strings.HasPrefix(res.Header.Get("Content-Type"), "text/") {
		return errors.New("update download unavailable")
	}
	if res.ContentLength > 0 && res.ContentLength != a.Size {
		return errVerification
	}
	file, err := os.CreateTemp(dir, "*.part")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash := sha256.New()
	out := io.MultiWriter(file, hash)
	var total int64
	var last time.Time
	body := io.LimitReader(res.Body, a.Size+1)
	buf := make([]byte, 64<<10)
	for {
		n, readErr := body.Read(buf)
		if err := ctx.Err(); err != nil {
			return err
		}
		if n > 0 {
			idle.Reset(20 * time.Second)
			total += int64(n)
			if total > a.Size {
				return errVerification
			}
			if _, err = out.Write(buf[:n]); err != nil {
				return err
			}
			if time.Since(last) >= 150*time.Millisecond || total == a.Size {
				report(total)
				last = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if total != a.Size || hex.EncodeToString(hash.Sum(nil))+".apk" != a.filename() {
		return errVerification
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, a.filename()))
}
