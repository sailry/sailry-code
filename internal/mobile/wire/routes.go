package wire

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"strings"

	"github.com/sailry/sailry-harness/sdk/mobile"
)

// Peers refreshes authenticated resource directories. A successful empty
// directory is distinct from a failed refresh, which returns nil.
func (c *Controller) Peers(ctx context.Context) ([]Object, error) {
	var peers []string
	if err := c.bridge.Call(ctx, c.ID, "peers", nil, &peers); err != nil {
		return nil, err
	}
	addresses := make([]Object, len(peers))
	for i, encoded := range peers {
		if err := decode(encoded, &addresses[i]); err != nil {
			return nil, err
		}
		address := addresses[i]
		// Connect uses entry_address, while UI identity comes from route.
		// Never let an incomplete child address become a direct dial.
		if EntryID(address) == "" || (!Direct(address) && address["entry_address"] == nil) {
			return nil, errors.New("invalid peer route")
		}
	}
	return addresses, nil
}

// EntryID accepts a bare address from pairing and a directory address.
func EntryID(address Object) string {
	target := String(address, "id")
	if target == "" || strings.Contains(target, "/") {
		return ""
	}
	entry := target
	if address["route"] != nil {
		route := mobile.ObjectAt(address, "route")
		entry = String(route, "entry")
		if entry == "" || strings.Contains(entry, "/") || (route["target"] != nil && String(route, "target") != target) {
			return ""
		}
	}
	if address["entry_address"] != nil {
		id := String(mobile.ObjectAt(address, "entry_address"), "id")
		if id == "" || strings.Contains(id, "/") || (address["route"] != nil && id != entry) {
			return ""
		}
		entry = id
	}
	if direct, ok := mobile.ObjectAt(address, "relationship")["direct"].(bool); ok && direct != (entry == target) {
		return ""
	}
	return entry
}

func Direct(address Object) bool {
	entry := EntryID(address)
	return entry != "" && entry == String(address, "id")
}

// LocalOnly reports a known set of private direct hints on the paired
// computer. A child resource's addresses are not the phone's dial targets.
// Avoid inferring a network problem for unknown or public transports.
func LocalOnly(address Object) bool {
	if address["entry_address"] != nil {
		address = mobile.ObjectAt(address, "entry_address")
	}
	hints := Objects(address, "addrs")
	for _, hint := range hints {
		parts := strings.Split(String(hint, "Libp2p"), "/")
		if len(parts) < 5 || (parts[1] != "ip4" && parts[1] != "ip6") || !(len(parts) == 5 && parts[3] == "tcp" || len(parts) == 6 && parts[3] == "udp" && parts[5] == "quic-v1") {
			return false
		}
		ip, err := netip.ParseAddr(parts[2])
		if err != nil || !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
			return false
		}
	}
	return len(hints) > 0
}

// RouteKey scopes selection and history even when two entries list the same
// resource or a resource is also paired directly.
func RouteKey(address Object) string {
	entry := EntryID(address)
	target := String(address, "id")
	if entry == "" || entry == target {
		return entry
	}
	return entry + "/" + target
}

func Unavailable(address Object) bool {
	return len(mobile.ObjectAt(address, "source_fault")) != 0
}

// MergePeers groups resources by saved entry. Successful discovery is
// authoritative for removals. A failed or incomplete directory may retain
// previously seen children only while the local entry is still trusted.
func MergePeers(saved, previous, discovered []Object) []Object {
	entries := make(map[string]Object)
	var order []string
	for _, peer := range saved {
		if id := RouteKey(peer); Direct(peer) && entries[id] == nil {
			order = append(order, id)
			entries[id] = peer
		}
	}
	if discovered != nil {
		clear(entries)
		for _, peer := range discovered {
			if Direct(peer) {
				entries[RouteKey(peer)] = peer
			}
		}
	}
	children := make(map[string][]Object)
	seen := make(map[string]bool)
	add := func(peers []Object, cached bool) {
		for _, peer := range peers {
			id, key := EntryID(peer), RouteKey(peer)
			entry := entries[id]
			if entry == nil || id == key || seen[key] {
				continue
			}
			incomplete := discovered == nil || entry["resource_routes_incomplete"] == true
			if cached && !incomplete {
				continue
			}
			if incomplete && !Unavailable(peer) {
				peer = maps.Clone(peer)
				peer["source_fault"] = Object{"code": "unavailable"}
			}
			children[id] = append(children[id], peer)
			seen[key] = true
		}
	}
	add(discovered, false)
	add(previous, true)
	result := make([]Object, 0, len(order)+len(seen))
	for _, id := range order {
		if peer := entries[id]; peer != nil {
			result = append(result, peer)
			result = append(result, children[id]...)
		}
	}
	return result
}
