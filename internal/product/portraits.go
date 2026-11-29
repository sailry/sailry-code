package product

import "github.com/sailry/sailry-harness/sdk/native/protocol"

// SailryPortrait is the gallery card used by Code's built-in contact.
const SailryPortrait = "ow-bear-red-panda"

// RegisterPortraits keeps appearances saved by earlier Code releases readable.
func RegisterPortraits() {
	if err := protocol.RegisterLegacyBotAvatar("ow-sailry", SailryPortrait); err != nil {
		panic(err)
	}
}
