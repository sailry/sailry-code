package mobile

import (
	"crypto/rand"
	"errors"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/local"
)

type keychain interface {
	Get(string) ([]byte, error)
	Set(string, []byte) error
	Delete(string) error
}

// Both MyGo generations accept the default write policy. Keep the inbox
// keychain independent of the beta's optional SecretOptions argument.
type inboxKeychain struct{ mygo.SecretsModule }

func (k inboxKeychain) Set(name string, value []byte) error {
	return k.SecretsModule.Set(name, value)
}

// The profile owner serializes key creation and unpair. If platform secrets
// are locked or storage is unavailable, keep the live view in memory only.
func openInbox(root, route string, keys keychain) *inbox.Repository {
	db, err := openHistory(root, route, keys)
	if err != nil {
		return inbox.NewRepository(nil)
	}
	return inbox.NewRepository(db)
}

func openHistory(root, route string, keys keychain) (*local.Store, error) {
	if root == "" || route == "" {
		return nil, local.ErrUnavailable
	}
	name := local.KeyName(route)
	key, err := keys.Get(name)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		key = make([]byte, 32)
		rand.Read(key)
		err = keys.Set(name, key)
	}
	if err != nil {
		return nil, err
	}
	return local.Open(root, route, key)
}

func forgetInbox(root, entry string, keys keychain) error {
	if entry == "" {
		return local.ErrUnavailable
	}
	err := keys.Delete(local.KeyName(entry))
	if errors.Is(err, mygo.ErrSecretNotFound) {
		err = nil
	}
	return errors.Join(err, local.Forget(root, entry))
}
