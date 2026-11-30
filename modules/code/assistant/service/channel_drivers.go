package assistant

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

// ChannelDriver describes the configuration a built-in transport needs. The Node
// combines these drivers with the installed package declarations for group binding.
type ChannelDriver struct {
	ID     string
	Label  string
	Fields []string
}

var ChannelDrivers = []ChannelDriver{
	{"feishu", "Feishu", []string{"app_id", "app_secret"}},
	{"wecom", "WeCom", []string{"bot_id", "secret"}},
	{"dingtalk", "DingTalk", []string{"app_id", "app_secret"}},
	{"slack", "Slack", []string{"app_token", "bot_token"}},
	{"discord", "Discord", []string{"bot_token"}},
	{"telegram", "Telegram", []string{"bot_token"}},
}

func BuiltinChannelDriver(id string) (ChannelDriver, bool) {
	for _, driver := range ChannelDrivers {
		if driver.ID == id {
			return driver, true
		}
	}
	return ChannelDriver{}, false
}

func ChannelSecretField(key string) bool {
	return strings.HasSuffix(key, "secret") || strings.HasSuffix(key, "token")
}

func (k SourceKind) Channel() bool { return k == SourceKindChannel || k == SourceKindPlugin }
func (s ProjectSource) ChannelKey() string {
	if s.Kind == SourceKindChannel {
		return "builtin:" + s.Driver
	}
	return s.PackageID
}

func validateBuiltinChannel(s ProjectSource) error {
	d, ok := BuiltinChannelDriver(s.Driver)
	if !ok || s.PackageID != "" || !strings.HasPrefix(s.TargetRecipient, "team:") || (s.Target != "" && !validSourceValue(s.Target, 128)) {
		return errors.New("select a built-in channel and group")
	}
	for _, key := range d.Fields {
		if !validSourceValue(s.Config[key], 512) {
			return errors.New("missing or invalid channel setting: " + key)
		}
	}
	for key := range s.Config {
		if !slices.Contains(d.Fields, key) {
			return errors.New("unknown channel setting")
		}
	}
	return nil
}

func (s ProjectSource) PublicChannel() ProjectSource {
	if s.Kind != SourceKindChannel {
		return s
	}
	s.Config = maps.Clone(s.Config)
	for key := range s.Config {
		if ChannelSecretField(key) {
			s.ConfiguredSecrets = append(s.ConfiguredSecrets, key)
			delete(s.Config, key)
		}
	}
	slices.Sort(s.ConfiguredSecrets)
	return s
}

// A blank secret on an edit keeps the existing credential for that driver.
func (s *ProjectSource) RetainChannelSecrets(old ProjectSource) {
	if s.Kind != SourceKindChannel || old.Kind != s.Kind || old.Driver != s.Driver {
		return
	}
	for _, id := range []string{"app_id", "bot_id"} {
		if old.Config[id] != s.Config[id] {
			return
		}
	}
	if s.Config == nil {
		s.Config = map[string]string{}
	}
	for key, value := range old.Config {
		if ChannelSecretField(key) && s.Config[key] == "" {
			s.Config[key] = value
		}
	}
}

// IMAccountKey never exposes a token as a connection key. Telegram shares
// one update cursor per bot across all target chats.
func (s ProjectSource) IMAccountKey() string {
	id := s.Config["app_id"]
	switch s.Driver {
	case "wecom":
		id = s.Config["bot_id"]
	case "telegram":
		id, _, _ = strings.Cut(s.Config["bot_token"], ":")
	case "discord":
		id = s.Config["bot_token"]
	case "slack":
		id = s.Config["app_token"]
	}
	return sourceHash(s.Driver, id)
}

func (s *Store) IMCursor(account string) (string, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	return data.IMCursors[account], err
}
func (s *Store) SaveIMCursor(source ProjectSource, account, cursor string) error {
	if !validSourceValue(cursor, 128) {
		return errors.New("invalid channel cursor")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if err := data.checkPushBinding(source); err != nil {
		return err
	}
	if data.IMCursors[account] == cursor {
		return nil
	}
	if data.IMCursors == nil {
		data.IMCursors = map[string]string{}
	}
	data.IMCursors[account] = cursor
	return s.save(data)
}
