package desktop

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	cryptossh "golang.org/x/crypto/ssh"
)

const (
	sshImportHintKey     = "ssh_import_banner"
	sshImportMaxKeyBytes = 48 * 1024
	sshImportMaxFiles    = 64
)

type sshImportKey struct {
	Path      string
	Name      string
	Encrypted bool
	Size      int64
}

type sshImportHost struct {
	Alias            string
	Notes            string
	Host             string
	Port             uint16
	Username         string
	IdentityFiles    []string
	KeyPath          string
	KeyName          string
	KeyFromDefault   bool
	KeyEncrypted     bool
	UnsupportedProxy bool
}

type sshScanResult struct {
	Dir         string
	Hosts       []sshImportHost
	Keys        []sshImportKey
	ConfigFound bool
}

func defaultSSHDir() (string, string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", "", err
	}
	defaultUser := strings.TrimSpace(os.Getenv("USER"))
	if cur, uErr := user.Current(); uErr == nil && strings.TrimSpace(cur.Username) != "" {
		defaultUser = strings.TrimSpace(cur.Username)
		if idx := strings.LastIndex(defaultUser, `\`); idx >= 0 && idx+1 < len(defaultUser) {
			defaultUser = defaultUser[idx+1:]
		}
	}
	return filepath.Join(home, ".ssh"), home, defaultUser, nil
}

func scanDefaultLocalSSH() (sshScanResult, error) {
	sshDir, home, defaultUser, err := defaultSSHDir()
	if err != nil {
		return sshScanResult{}, err
	}
	return scanSSHDir(sshDir, home, defaultUser)
}

func scanCustomSSHDir(dir string) (sshScanResult, error) {
	_, home, defaultUser, err := defaultSSHDir()
	if err != nil {
		home = ""
	}
	return scanSSHDir(dir, home, defaultUser)
}

func scanLocalSSH(homeDir, defaultUser string) (sshScanResult, error) {
	return scanSSHDir(filepath.Join(homeDir, ".ssh"), homeDir, defaultUser)
}

func scanSSHDir(sshDir, homeDir, defaultUser string) (sshScanResult, error) {
	sshDir = filepath.Clean(sshDir)
	keys := scanSSHKeys(sshDir)
	keyByPath := make(map[string]sshImportKey, len(keys))
	for _, k := range keys {
		keyByPath[filepath.Clean(k.Path)] = k
	}

	configPath := filepath.Join(sshDir, "config")
	parser := &sshConfigParser{
		homeDir: homeDir,
		sshDir:  sshDir,
		visited: map[string]bool{},
		byAlias: map[string]*sshParsedHost{},
	}
	if _, err := os.Stat(configPath); err == nil {
		parser.configFound = true
		parser.parseFile(configPath)
	}

	var defaultKey *sshImportKey
	if len(keys) > 0 {
		k := keys[0]
		defaultKey = &k
	}

	hosts := make([]sshImportHost, 0, len(parser.order))
	for _, alias := range parser.order {
		raw := parser.byAlias[alias]
		hostName := firstNonEmpty(raw.hostName, alias)
		port := raw.port
		if port == 0 {
			port = parser.wildcard.port
		}
		if port == 0 {
			port = 22
		}
		username := firstNonEmpty(raw.user, parser.wildcard.user, defaultUser)
		identityFiles := make([]string, 0, len(raw.identityFiles)+len(parser.wildcard.identityFiles))
		identityFiles = append(identityFiles, raw.identityFiles...)
		identityFiles = append(identityFiles, parser.wildcard.identityFiles...)

		var keyPath, keyName string
		var keyEncrypted, keyFromDefault bool
		for _, candidate := range identityFiles {
			clean := filepath.Clean(candidate)
			if k, ok := keyByPath[clean]; ok {
				keyPath, keyName, keyEncrypted = k.Path, k.Name, k.Encrypted
				break
			}
			if k, ok := inspectSSHPrivateKey(clean); ok {
				keyByPath[clean] = k
				keyPath, keyName, keyEncrypted = k.Path, k.Name, k.Encrypted
				break
			}
		}
		if keyPath == "" && defaultKey != nil {
			keyPath = defaultKey.Path
			keyName = defaultKey.Name
			keyEncrypted = defaultKey.Encrypted
			keyFromDefault = true
		}

		hosts = append(hosts, sshImportHost{
			Alias:            alias,
			Notes:            sanitizeSSHNote(raw.notes),
			Host:             hostName,
			Port:             port,
			Username:         username,
			IdentityFiles:    identityFiles,
			KeyPath:          keyPath,
			KeyName:          keyName,
			KeyFromDefault:   keyFromDefault,
			KeyEncrypted:     keyEncrypted,
			UnsupportedProxy: raw.hasProxy || parser.wildcard.hasProxy,
		})
	}

	return sshScanResult{
		Dir:         sshDir,
		Hosts:       hosts,
		Keys:        keys,
		ConfigFound: parser.configFound,
	}, nil
}

func scanSSHKeys(sshDir string) []sshImportKey {
	entries, err := os.ReadDir(sshDir)
	if err != nil {
		return nil
	}
	var keys []sshImportKey
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".pub") || lower == "config" ||
			strings.HasPrefix(lower, "known_hosts") || strings.HasPrefix(lower, "authorized_keys") {
			continue
		}
		full := filepath.Join(sshDir, name)
		if k, ok := inspectSSHPrivateKey(full); ok {
			keys = append(keys, k)
		}
	}
	standardOrder := map[string]int{
		"id_ed25519":    1,
		"id_rsa":        2,
		"id_ecdsa":      3,
		"id_ed25519_sk": 4,
		"id_ecdsa_sk":   5,
	}
	slices.SortFunc(keys, func(a, b sshImportKey) int {
		pa, pb := standardOrder[a.Name], standardOrder[b.Name]
		switch {
		case pa > 0 && pb > 0 && pa != pb:
			return pa - pb
		case pa > 0 && pb == 0:
			return -1
		case pa == 0 && pb > 0:
			return 1
		default:
			return strings.Compare(a.Name, b.Name)
		}
	})
	return keys
}

func inspectSSHPrivateKey(path string) (sshImportKey, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > sshImportMaxKeyBytes {
		return sshImportKey{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return sshImportKey{}, false
	}
	defer clear(raw)

	trimmed := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(trimmed, []byte("-----BEGIN ")) || !bytes.Contains(trimmed, []byte("PRIVATE KEY-----")) {
		return sshImportKey{}, false
	}
	encrypted := false
	if _, err := cryptossh.ParseRawPrivateKey(trimmed); err != nil {
		var missing *cryptossh.PassphraseMissingError
		if !errors.As(err, &missing) {
			return sshImportKey{}, false
		}
		encrypted = true
	}
	return sshImportKey{
		Path:      filepath.Clean(path),
		Name:      filepath.Base(path),
		Encrypted: encrypted,
		Size:      info.Size(),
	}, true
}

func readSSHPrivateKeyForImport(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() || info.Size() == 0 || info.Size() > sshImportMaxKeyBytes {
		return nil, errors.New("invalid SSH private key size")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(trimmed, []byte("-----BEGIN ")) || !bytes.Contains(trimmed, []byte("PRIVATE KEY-----")) {
		clear(raw)
		return nil, errors.New("unsupported SSH private key format")
	}
	return raw, nil
}

type sshParsedHost struct {
	notes         string
	hostName      string
	port          uint16
	user          string
	identityFiles []string
	hasProxy      bool
}

type sshConfigParser struct {
	homeDir     string
	sshDir      string
	configFound bool
	visited     map[string]bool
	order       []string
	byAlias     map[string]*sshParsedHost
	wildcard    sshParsedHost
}

func (p *sshConfigParser) parseFile(path string) {
	clean := filepath.Clean(path)
	if p.visited[clean] || len(p.visited) >= sshImportMaxFiles {
		return
	}
	p.visited[clean] = true

	f, err := os.Open(clean)
	if err != nil {
		return
	}
	defer f.Close()

	var current []*sshParsedHost
	var inWildcard bool
	var pendingComments []string

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			pendingComments = nil
			continue
		}
		if strings.HasPrefix(line, "#") {
			if note := strings.TrimSpace(strings.TrimLeft(line, "#")); note != "" {
				pendingComments = append(pendingComments, note)
			}
			continue
		}

		key, val, ok := splitSSHConfigLine(line)
		if !ok {
			pendingComments = nil
			continue
		}
		lowerKey := strings.ToLower(key)
		switch lowerKey {
		case "include":
			pendingComments = nil
			for _, pattern := range splitSSHConfigValues(val) {
				expanded := expandSSHPath(pattern, p.homeDir, p.sshDir)
				matches, gErr := filepath.Glob(expanded)
				if gErr != nil {
					continue
				}
				slices.Sort(matches)
				for _, match := range matches {
					p.parseFile(match)
				}
			}
		case "match":
			pendingComments = nil
			current = nil
			inWildcard = false
		case "host":
			notes := strings.Join(pendingComments, "; ")
			pendingComments = nil
			current = nil
			inWildcard = false
			for _, pattern := range splitSSHConfigValues(val) {
				if pattern == "*" {
					inWildcard = true
					continue
				}
				if strings.HasPrefix(pattern, "!") || strings.ContainsAny(pattern, "*?") {
					continue
				}
				entry, exists := p.byAlias[pattern]
				if !exists {
					entry = &sshParsedHost{notes: notes}
					p.byAlias[pattern] = entry
					p.order = append(p.order, pattern)
				} else if entry.notes == "" && notes != "" {
					entry.notes = notes
				}
				current = append(current, entry)
			}
		default:
			pendingComments = nil
			apply := func(target *sshParsedHost) {
				switch lowerKey {
				case "hostname":
					if target.hostName == "" {
						target.hostName = unquoteSSHValue(val)
					}
				case "port":
					if target.port == 0 {
						if n, err := strconv.Atoi(unquoteSSHValue(val)); err == nil && n > 0 && n <= 65535 {
							target.port = uint16(n)
						}
					}
				case "user":
					if target.user == "" {
						target.user = unquoteSSHValue(val)
					}
				case "identityfile":
					v := unquoteSSHValue(val)
					if v != "" {
						target.identityFiles = append(target.identityFiles, expandSSHPath(v, p.homeDir, p.sshDir))
					}
				case "proxyjump", "proxycommand":
					v := strings.ToLower(unquoteSSHValue(val))
					if v != "" && v != "none" {
						target.hasProxy = true
					}
				}
			}
			for _, target := range current {
				apply(target)
			}
			if inWildcard {
				apply(&p.wildcard)
			}
		}
	}
}

func splitSSHConfigLine(line string) (string, string, bool) {
	line = stripInlineSSHComment(line)
	if line == "" {
		return "", "", false
	}
	for i, r := range line {
		if unicode.IsSpace(r) || r == '=' {
			key := strings.TrimSpace(line[:i])
			rest := strings.TrimSpace(line[i+1:])
			rest = strings.TrimLeft(rest, "= \t")
			if key == "" || rest == "" {
				return "", "", false
			}
			return key, rest, true
		}
	}
	return "", "", false
}

func stripInlineSSHComment(line string) string {
	inQuotes := false
	for i, r := range line {
		switch r {
		case '"':
			inQuotes = !inQuotes
		case '#':
			if !inQuotes {
				return strings.TrimSpace(line[:i])
			}
		}
	}
	return strings.TrimSpace(line)
}

func splitSSHConfigValues(raw string) []string {
	var out []string
	var cur strings.Builder
	inQuotes := false
	for _, r := range raw {
		switch {
		case r == '"':
			inQuotes = !inQuotes
		case unicode.IsSpace(r) && !inQuotes:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func unquoteSSHValue(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		return raw[1 : len(raw)-1]
	}
	return raw
}

func expandSSHPath(raw, homeDir, sshDir string) string {
	raw = unquoteSSHValue(raw)
	switch {
	case raw == "~":
		return homeDir
	case strings.HasPrefix(raw, "~/"):
		return filepath.Join(homeDir, raw[2:])
	case !filepath.IsAbs(raw):
		return filepath.Join(sshDir, raw)
	default:
		return raw
	}
}

func sanitizeSSHNote(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(raw))
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if len(cleaned) > 512 {
		cleaned = strings.TrimSpace(cleaned[:512])
	}
	return cleaned
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
