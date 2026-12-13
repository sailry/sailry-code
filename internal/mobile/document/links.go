package document

import (
	"io/fs"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Origin is captured when rendering a document. A path is resolved against
// this file and worktree, never the device filesystem or another project.
type Origin struct {
	Session, Turn, Worktree, Root, Path string
}

type Target struct {
	File                                  Source
	Web, Session, Artifact, Image, Anchor string
	Task                                  int64
}

var (
	uuid       = regexp.MustCompile("^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")
	lineSuffix = regexp.MustCompile(":[1-9][0-9]*(:[1-9][0-9]*)?$")
)

func ValidWebLink(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || u.Opaque != "" || strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return false
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())
}

func identifier(u *url.URL) string {
	if u.RawQuery != "" || u.ForceQuery || u.User != nil || u.Path != "" {
		return ""
	}
	switch {
	case u.Host != "" && u.Fragment == "" && u.Opaque == "":
		return strings.ToLower(u.Host)
	case u.Host == "" && u.Opaque == "":
		return strings.ToLower(u.Fragment)
	case u.Host == "" && u.Fragment == "":
		return strings.ToLower(u.Opaque)
	}
	return ""
}

func validUUID(id string) bool {
	return uuid.MatchString(id) && id != "00000000-0000-0000-0000-000000000000"
}

func Resolve(origin Origin, raw string) (Target, bool) {
	if raw == "" || len(raw) > 8192 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 || strings.HasPrefix(raw, "//") {
		return Target{}, false
	}
	if isDrive(raw) {
		raw = "/" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return Target{}, false
	}
	switch u.Scheme {
	case "https", "http":
		return Target{Web: raw}, ValidWebLink(raw)
	case "sailry-task":
		id := strings.TrimPrefix(identifier(u), "t-")
		n, err := strconv.ParseInt(id, 10, 64)
		return Target{Task: n}, err == nil && n > 0 && strconv.FormatInt(n, 10) == id
	case "sailry-session":
		id := identifier(u)
		return Target{Session: id}, validUUID(id)
	case "sailry-artifact":
		id := identifier(u)
		return Target{Artifact: id}, origin.Session != "" && validUUID(id)
	case "sailry-image":
		slash := strings.LastIndexByte(u.Opaque, '/')
		if slash < 1 {
			return Target{}, false
		}
		call, index := u.Opaque[:slash], u.Opaque[slash+1:]
		n, err := strconv.ParseUint(index, 10, 64)
		name, decodeErr := url.PathUnescape(call)
		if err != nil || decodeErr != nil || name == "" || len(name) > 512 || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strconv.FormatUint(n, 10) != index || origin.Session == "" {
			return Target{}, false
		}
		return Target{Image: name + "/" + index}, true
	case "", "file":
		if u.Host != "" || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery {
			return Target{}, false
		}
		if u.Path == "" && u.Fragment != "" && u.Scheme == "" {
			return Target{Anchor: u.Fragment}, true
		}
		name := lineSuffix.ReplaceAllString(u.Path, "")
		if u.Scheme == "file" && !strings.HasPrefix(name, "/") {
			return Target{}, false
		}
		file, ok := origin.File(name)
		return Target{File: file, Anchor: u.Fragment}, ok
	}
	return Target{}, false
}

// Resolve uses the same captured file version for an inline preview and
// a tap. Published paths are worktree-relative, unlike links inside a file.
func (l Links) Resolve(raw string) (Target, bool) {
	target, ok := Resolve(l.Origin, raw)
	if !ok || target.File.Path == "" {
		return target, ok
	}
	base := l.Origin
	base.Path = ""
	for i := len(l.Published) - 1; i >= 0; i-- {
		item := l.Published[i]
		if item.Path == "" || item.Worktree != base.Worktree || item.Session != base.Session {
			continue
		}
		if file, valid := base.File(item.Path); valid && file.Path == target.File.Path {
			item.Path = file.Path
			target.File = item
			break
		}
	}
	return target, true
}

// Artifact uses the publication in the current turn. An unversioned link
// must be resolved from the session catalog, never an unrelated turn.
func (l Links) Artifact(id string) Source {
	d := Source{Session: l.Origin.Session, ArtifactID: id}
	for _, item := range l.Published {
		if item.Session == l.Origin.Session && item.ArtifactID == id && item.Revision > d.Revision {
			d = item
		}
	}
	return d
}

func isDrive(s string) bool {
	return len(s) > 2 && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z') && s[1] == ':' && (s[2] == '/' || s[2] == '\\')
}

func (o Origin) File(name string) (Source, bool) {
	if o.Worktree == "" || name == "" || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.HasSuffix(name, "/") {
		return Source{}, false
	}
	name = strings.ReplaceAll(name, "\\", "/")
	root := strings.TrimRight(strings.ReplaceAll(o.Root, "\\", "/"), "/")
	if strings.HasPrefix(name, "//") {
		return Source{}, false
	}
	if strings.HasPrefix(name, "/") && isDrive(name[1:]) {
		name = name[1:]
	}
	if strings.HasPrefix(name, "/") || isDrive(name) {
		if root == "" || len(name) <= len(root) || name[len(root)] != '/' || !(name[:len(root)] == root || isDrive(root) && strings.EqualFold(name[:len(root)], root)) {
			return Source{}, false
		}
		name = name[len(root)+1:]
		if !fs.ValidPath(name) {
			return Source{}, false
		}
	} else {
		name = path.Join(path.Dir(o.Path), name)
	}
	if name == "." || !fs.ValidPath(name) || strings.Contains(name, ":") {
		return Source{}, false
	}
	return Source{Worktree: o.Worktree, Session: o.Session, Turn: o.Turn, Path: name, Name: path.Base(name)}, true
}
