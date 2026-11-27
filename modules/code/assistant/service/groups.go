package assistant

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const groupKeyPrefix = "group:"

// GroupID identifies a profile-local group independently of its name and members.
type GroupID string

func (id GroupID) valid() bool {
	var value [16]byte
	if len(id) != hex.EncodedLen(len(value)) || string(id) != strings.ToLower(string(id)) {
		return false
	}
	_, err := hex.Decode(value[:], []byte(id))
	return err == nil && value != [16]byte{}
}

// IsGroupKey reports whether a recipient key is in the custom group namespace.
func IsGroupKey(key string) bool {
	id, ok := strings.CutPrefix(key, groupKeyPrefix)
	return ok && GroupID(id).valid()
}

type GroupMemberKind string

const (
	GroupMemberTeam GroupMemberKind = "team"
	GroupMemberRole GroupMemberKind = "role"
)

// GroupMember refers to a team or role, not its display name or current revision.
type GroupMember struct {
	Kind GroupMemberKind `json:"kind"`
	ID   string          `json:"id"`
}

func (m GroupMember) Key() string { return string(m.Kind) + ":" + m.ID }

func (m GroupMember) valid() bool {
	// Team and role IDs share the protocol's canonical UUID text encoding.
	var id protocol.TeamID
	return (m.Kind == GroupMemberTeam || m.Kind == GroupMemberRole) &&
		id.UnmarshalText([]byte(m.ID)) == nil && id.String() == m.ID
}

// Group stores the display name and member selection only. Sessions and their
// history are owned by Node, not by a group definition or a legacy Binding.
type Group struct {
	ID      GroupID       `json:"id"`
	Name    string        `json:"name"`
	Members []GroupMember `json:"members"`
}

// Key is the stable recipient key and conversation association ID.
func (g Group) Key() string { return groupKeyPrefix + string(g.ID) }

type GroupDraft struct {
	Name    string
	Members []GroupMember
}

func validGroupMembers(members []GroupMember) bool {
	if len(members) == 0 {
		return false
	}
	seen := make(map[GroupMember]bool, len(members))
	for _, member := range members {
		if !member.valid() || seen[member] {
			return false
		}
		seen[member] = true
	}
	return true
}

// CreateGroup saves a named recipient without creating a session or project binding.
// Duplicate names are valid; neither lookup nor history uses the display name.
func (s *Store) CreateGroup(draft GroupDraft) (Group, error) {
	name := strings.TrimSpace(draft.Name)
	if name == "" {
		return Group{}, errors.New("group name is required")
	}
	members := slices.Clone(draft.Members)
	if !validGroupMembers(members) {
		return Group{}, errors.New("select one or more distinct team or role members")
	}

	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return Group{}, err
	}
	group := Group{Name: name, Members: members}
	for {
		var value [16]byte
		rand.Read(value[:])
		group.ID = GroupID(hex.EncodeToString(value[:]))
		if value != [16]byte{} && !slices.ContainsFunc(data.Groups, func(g Group) bool { return g.ID == group.ID }) {
			break
		}
	}
	data.Groups = append(data.Groups, group)
	if err := s.save(data); err != nil {
		return Group{}, err
	}
	return group, nil
}
