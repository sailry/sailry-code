// Package updates checks official release metadata and verifies Android downloads.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/product"
)

const (
	androidAPK       = "Sailry-android-arm64.apk"
	metadataLimit    = 1 << 20
	firstNativeBuild = 61
)

type release struct {
	Tag     string  `json:"tag_name"`
	Draft   *bool   `json:"draft"`
	Preview *bool   `json:"prerelease"`
	Page    string  `json:"html_url"`
	Assets  []asset `json:"assets"`
}

type asset struct {
	Digest string `json:"digest"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Label  string `json:"label"`
	Size   int64  `json:"size"`
	URL    string `json:"browser_download_url"`
}

type installed struct {
	os, arch, version string
	build             int
	preview           bool
}

type status int

const (
	unavailable status = iota
	current
	available
)

// The public version and the platform build must both permit an upgrade.
// A repackaging can bump only the build. A tag alone cannot establish that
// the native app has a compatible distribution.
func (r release) match(app installed) (int, status) {
	if app.preview || app.arch != "arm64" || app.build < firstNativeBuild {
		return 0, unavailable
	}
	var name, prefix string
	switch app.os {
	case "android":
		name, prefix = androidAPK, "Android build "
	case "ios":
		name, prefix = "Sailry-ios.ipa", "iOS build "
	default:
		return 0, unavailable
	}
	var build int
	for _, a := range r.Assets {
		if a.Name != name {
			continue
		}
		digits, ok := strings.CutPrefix(a.Label, prefix)
		n, err := strconv.Atoi(digits)
		if build != 0 || a.State != "uploaded" || a.Size <= 0 ||
			a.URL != product.Desktop().Release.Downloads+"/"+r.Tag+"/"+name ||
			!ok || err != nil || n < firstNativeBuild || n > 2_100_000_000 || strconv.Itoa(n) != digits {
			return 0, unavailable
		}
		build = n
	}
	if build == 0 {
		return 0, unavailable
	}
	version, _, _ := strings.Cut(app.version, "-")
	local, remote := stableTag.FindStringSubmatch("v"+version), stableTag.FindStringSubmatch(r.Tag)
	if local == nil || remote == nil {
		return 0, unavailable
	}
	for i := 1; i < len(local); i++ {
		a, _ := strconv.Atoi(local[i])
		b, _ := strconv.Atoi(remote[i])
		if a > b {
			return build, current
		}
		if a < b {
			break
		}
	}
	if build > app.build {
		return build, available
	}
	return build, current
}

var (
	stableTag   = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	errMetadata = errors.New("invalid public release metadata")
)

// Build the browser target from the product identity, never from a response.
// An unavailable feed still leaves the official releases page accessible.
func releasePage(tag string) string {
	base := strings.TrimSuffix(product.Desktop().Release.Downloads, "/download")
	if stableTag.MatchString(tag) {
		return base + "/tag/" + tag
	}
	return base
}

func latest(ctx context.Context, transport http.RoundTripper) (release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, product.Desktop().Release.Source+"/latest", nil)
	if err != nil {
		return release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Sailry-Code-Mobile/"+product.Version)
	client := http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return release{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > metadataLimit {
		return release{}, errMetadata
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, metadataLimit+1))
	if err != nil {
		return release{}, err
	}
	var candidate release
	if len(body) > metadataLimit || json.Unmarshal(body, &candidate) != nil ||
		candidate.Draft == nil || *candidate.Draft || candidate.Preview == nil || *candidate.Preview ||
		!stableTag.MatchString(candidate.Tag) || candidate.Page != releasePage(candidate.Tag) {
		return release{}, errMetadata
	}
	return candidate, nil
}
