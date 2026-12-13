package wire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// DemoPIN is reserved for local use. It must never enter the pairing service.
const DemoPIN = "888888"

func ValidPIN(pin string) bool {
	if len(pin) != 6 || pin == DemoPIN {
		return false
	}
	for i := range len(pin) {
		if pin[i] < '0' || pin[i] > '9' {
			return false
		}
	}
	return true
}

var errInvitation = errors.New("invalid mobile pairing invitation")

// ParseQR accepts only remote invitations. Host invitations change the
// direction of trust and must not be used to pair a phone.
func ParseQR(payload string) (pin, origin string, err error) {
	if len(payload) > 2048 || strings.Contains(payload, "#") {
		return "", "", errInvitation
	}
	u, err := url.Parse(payload)
	if err != nil || u.Scheme != "sailry" || u.Host != "pair" || u.User != nil || u.Path != "" {
		return "", "", errInvitation
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || q.Get("role") != "remote" || !ValidPIN(q.Get("code")) {
		return "", "", errInvitation
	}
	for key, values := range q {
		if (key != "role" && key != "code" && key != "origin") || len(values) != 1 {
			return "", "", errInvitation
		}
	}
	origin = strings.TrimSpace(q.Get("origin"))
	if !validOrigin(origin) {
		return "", "", errInvitation
	}
	return q.Get("code"), origin, nil
}

func validOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(origin, "#") || u.Path != "" && u.Path != "/" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()
}

func (c *Controller) Pair(ctx context.Context, pin, origin string) (Object, error) {
	if !ValidPIN(pin) || !validOrigin(origin) {
		return nil, errInvitation
	}
	var encoded string
	if err := c.bridge.Call(ctx, c.ID, "pair_pin", Object{"pin": pin, "origin": origin}, &encoded); err != nil {
		return nil, err
	}
	var address Object
	if err := decode(encoded, &address); err != nil {
		return nil, err
	}
	return address, nil
}

// HasSavedPeers is a startup hint only. The controller remains authoritative
// for trust. A fresh install can enter demo mode without opening any network.
func HasSavedPeers(path string) bool {
	file, err := os.Open(filepath.Join(path, "peers.json"))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	defer file.Close()
	var record struct {
		Peers []struct{ Removed bool }
	}
	if json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&record) != nil || record.Peers == nil {
		return true
	}
	for _, peer := range record.Peers {
		if !peer.Removed {
			return true
		}
	}
	return false
}
