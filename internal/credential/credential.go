// Package credential handles reading and writing stored credentials.
// Credentials live at $XDG_CONFIG_HOME/agent-sql/credentials.json.
// On macOS, sensitive values are stored in the system Keychain.
package credential

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"path/filepath"

	"github.com/shhac/lib-agent-cli/creds"
	keyring "github.com/shhac/lib-agent-keyring"

	"github.com/shhac/agent-sql/internal/config"
	"github.com/shhac/agent-sql/internal/driver/snowflake"
	"github.com/shhac/agent-sql/internal/errors"
)

// Credential is a resolved credential: the real username and password,
// wherever they were stored — or, for a kind that logs a person in, what the
// login is for. Such a credential has no secret of its own; its session is
// kept apart (see snowflakeoauth.go).
type Credential struct {
	Kind            string
	Username        string
	Password        string
	WritePermission bool
	// Account and Role are set for KindSnowflakeOAuth: the one Snowflake
	// account the login is for, and the role its tokens are limited to.
	Account string
	Role    string
}

// The kinds of credential. A stored entry with no kind is a password.
const (
	KindPassword       = ""
	KindSnowflakeOAuth = "snowflake-oauth"
)

// passwordKindName is how the default kind is spelled where a person has to
// name it; stored, it is the absence of a kind.
const passwordKindName = "password"

// ParseKind reads a kind as a person writes it: nothing or "password" for
// the default, otherwise a kind's own name.
func ParseKind(name string) (string, error) {
	switch name {
	case "", passwordKindName:
		return KindPassword, nil
	case KindSnowflakeOAuth:
		return KindSnowflakeOAuth, nil
	}
	return "", errors.New(
		fmt.Sprintf("Unknown credential kind %q. Valid: %s, %s.", name, passwordKindName, KindSnowflakeOAuth),
		errors.FixableByAgent,
	)
}

// LogsIn reports whether the credential is a login rather than a stored
// secret.
func (c Credential) LogsIn() bool { return logsIn(c.Kind) }

// LogsIn reports the same of a credential that has only been described.
func (s Summary) LogsIn() bool { return logsIn(s.Kind) }

func logsIn(kind string) bool { return kind == KindSnowflakeOAuth }

// unknownKind is a stored kind this version cannot use: written by a newer
// one, or by hand. It is refused rather than read as a password with none.
func unknownKind(name, kind string) *errors.QueryError {
	return errors.New(
		fmt.Sprintf("Credential %q is of kind %q, which this version of agent-sql does not know.", name, kind),
		errors.FixableByHuman,
	).WithHint("Upgrade agent-sql, or re-add the credential.")
}

// Storage names where a credential's secret lives.
const (
	StorageKeychain = "keychain"
	StorageFile     = "file"
	// StorageNone: the credential holds no secret. Its login session, once
	// there is one, is in the keychain and nowhere else.
	StorageNone = "none"
)

// keychainSentinel stands in the index for a value held in the OS keychain.
// It never leaves this package: a credential whose secret cannot be read is an
// error, not a credential whose password is this string.
const keychainSentinel = "__KEYCHAIN__"

// indexEntry is one record of credentials.json. KeychainManaged and the
// sentinels say the same thing twice; both are written because that is the
// format existing files use, and KeychainManaged is the one that is read.
type indexEntry struct {
	Kind            string `json:"kind,omitempty"`
	Username        string `json:"username,omitempty"`
	Password        string `json:"password,omitempty"`
	WritePermission bool   `json:"writePermission"`
	KeychainManaged bool   `json:"keychainManaged,omitempty"`
	Account         string `json:"account,omitempty"`
	Role            string `json:"role,omitempty"`
}

func loginEntry(cred Credential) indexEntry {
	return indexEntry{Kind: cred.Kind, Account: cred.Account, Role: cred.Role, WritePermission: cred.WritePermission}
}

func plaintextEntry(cred Credential) indexEntry {
	return indexEntry{Username: cred.Username, Password: cred.Password, WritePermission: cred.WritePermission}
}

func keychainEntry(cred Credential) indexEntry {
	return indexEntry{
		Username: keychainSentinel, Password: keychainSentinel,
		WritePermission: cred.WritePermission, KeychainManaged: true,
	}
}

// keychainSecret is the JSON held in one keychain item, keyed by the
// credential's name. writePermission rides along because items written by
// earlier versions carry it; the index is what decides write permission.
type keychainSecret struct {
	Username        string `json:"username,omitempty"`
	Password        string `json:"password,omitempty"`
	WritePermission bool   `json:"writePermission"`
}

// secretStore is the slice of the OS keychain this package uses, so tests can
// stand in a locked or failing one.
type secretStore interface {
	Status() keyring.Status
	Get(account string) (string, bool)
	Set(account, secret string) error
	Delete(account string) error
}

// keychainService owns the reverse-domain namespace for this CLI's secrets.
const keychainService = "app.paulie.agent-sql"

// MCPKeychainService is the Keychain service for the MCP server's local-OAuth
// secrets — the CLI's service plus a ".mcp" namespace, separate from the API creds.
func MCPKeychainService() string { return keychainService + ".mcp" }

var keychain secretStore = creds.NewKeychain(keychainService)

func credentialsPath() string {
	return filepath.Join(config.ConfigDir(), "credentials.json")
}

// store is the shared credential file: 0600 writes into a 0700 parent, atomic
// replacement, and Update for a locked read-modify-write. This used to be
// hand-rolled here with os.ReadFile/os.WriteFile, which carried a lost-update
// race: two concurrent writers (e.g. two `conn add` invocations) could each
// build their write from a snapshot taken before the other landed, and the
// loser's entry silently vanished. For a credential that has already been
// pushed to the OS keychain by the time the index write happens, a lost entry
// is worse than a lost write: the secret is still in the keychain, but
// nothing references it — `auth list` can't show it and `auth remove` can't
// delete it, since it looks the name up in the index first.
func store() creds.Store {
	return creds.Store{Path: credentialsPath()}
}

func readIndex() map[string]indexEntry {
	entries := map[string]indexEntry{}
	if err := store().Load(&entries); err != nil {
		return make(map[string]indexEntry)
	}
	if entries == nil {
		entries = make(map[string]indexEntry)
	}
	return entries
}

// updateIndex applies mutate to the index under an exclusive lock, so two
// concurrent credential writes serialize instead of clobbering each other.
func updateIndex(mutate func(entries map[string]indexEntry) error) error {
	entries := map[string]indexEntry{}
	return store().Update(&entries, func() error {
		if entries == nil {
			entries = make(map[string]indexEntry)
		}
		return mutate(entries)
	})
}

// Get returns the named credential, or nil when there is none. A credential
// whose secret is in a keychain that cannot be read right now is an error: the
// alternative is handing a driver the placeholder as though it were a password.
func Get(name string) (*Credential, error) {
	entry, ok := readIndex()[name]
	if !ok {
		return nil, nil
	}
	if logsIn(entry.Kind) {
		return &Credential{
			Kind: entry.Kind, Account: entry.Account, Role: entry.Role, WritePermission: entry.WritePermission,
		}, nil
	}
	if entry.Kind != KindPassword {
		return nil, unknownKind(name, entry.Kind)
	}
	if !entry.KeychainManaged {
		return &Credential{Username: entry.Username, Password: entry.Password, WritePermission: entry.WritePermission}, nil
	}
	secret, err := readKeychain(name)
	if err != nil {
		return nil, err
	}
	return &Credential{Username: secret.Username, Password: secret.Password, WritePermission: entry.WritePermission}, nil
}

// Summary describes a credential without resolving its secret.
type Summary struct {
	Name            string
	Kind            string
	WritePermission bool
	Storage         string
}

// Exists reports whether a credential of that name is stored. It reads only
// the index, so it never touches the keychain.
func Exists(name string) bool {
	_, ok := readIndex()[name]
	return ok
}

// Describe returns the stored facts about a credential that are not secret.
func Describe(name string) (Summary, bool) {
	entry, ok := readIndex()[name]
	if !ok {
		return Summary{}, false
	}
	storage := StorageFile
	switch {
	case logsIn(entry.Kind):
		storage = StorageNone
	case entry.KeychainManaged:
		storage = StorageKeychain
	}
	return Summary{Name: name, Kind: entry.Kind, WritePermission: entry.WritePermission, Storage: storage}, true
}

// Store saves a credential and reports where its secret went: the OS keychain
// when there is one, credentials.json otherwise. A locked keychain is refused
// rather than treated as absent, which would quietly move a secret to disk.
func Store(name string, cred Credential) (storage string, err error) {
	if cred.LogsIn() {
		if _, err := snowflake.Origin(cred.Account); err != nil {
			return "", err
		}
	}
	// Whatever was logged in under this name was logged in for the credential
	// being replaced: another account, another role, or none at all.
	if err := forgetSession(context.Background(), name); err != nil {
		return "", err
	}
	entry, storage, err := placeSecret(name, cred)
	if err != nil {
		return "", err
	}

	// The index write is the step that must not race: if the keychain took
	// the secret above, it already holds it by the time this runs, so an
	// entry lost to a concurrent writer would leave that secret referenced by
	// nothing.
	if err := updateIndex(func(entries map[string]indexEntry) error {
		entries[name] = entry
		return nil
	}); err != nil {
		return "", err
	}
	return storage, nil
}

func placeSecret(name string, cred Credential) (indexEntry, string, error) {
	if cred.LogsIn() {
		// A password stored under this name before would otherwise stay in
		// the keychain with nothing pointing at it.
		if err := deleteKeychain(name); err != nil {
			return indexEntry{}, "", err
		}
		return loginEntry(cred), StorageNone, nil
	}
	switch keychain.Status() {
	case keyring.Locked:
		return indexEntry{}, "", lockedError(name, "stored")
	case keyring.Ready:
		if writeKeychain(name, cred) == nil {
			return keychainEntry(cred), StorageKeychain, nil
		}
		// A keychain that answers but will not take the write still leaves the
		// secret needing a home. Clear whatever an earlier add left there so
		// the plaintext copy is the only one.
		_ = keychain.Delete(name)
	}
	return plaintextEntry(cred), StorageFile, nil
}

// Remove deletes a credential. A keychain-held secret goes first: removing the
// index entry while the secret stays would orphan it, with nothing left to
// find or delete it by.
func Remove(name string) error {
	return updateIndex(func(entries map[string]indexEntry) error {
		entry, ok := entries[name]
		if !ok {
			return &NotFoundError{Name: name}
		}
		if entry.KeychainManaged {
			if err := deleteKeychain(name); err != nil {
				return err
			}
		}
		if err := forgetSession(context.Background(), name); err != nil {
			return err
		}
		delete(entries, name)
		return nil
	})
}

// List returns all credential names.
func List() []string {
	entries := readIndex()
	names := make([]string, 0, len(entries))
	for k := range entries {
		names = append(names, k)
	}
	return names
}

// NotFoundError is returned when a credential doesn't exist.
type NotFoundError struct {
	Name string
}

func (e *NotFoundError) Error() string {
	return "Credential not found: " + e.Name
}

func readKeychain(name string) (keychainSecret, error) {
	switch keychain.Status() {
	case keyring.Locked:
		return keychainSecret{}, lockedError(name, "read")
	case keyring.Unavailable:
		return keychainSecret{}, unreadableError(name, "but no OS keychain is available here")
	}
	raw, ok := keychain.Get(name)
	if !ok {
		return keychainSecret{}, unreadableError(name, "but it is not there")
	}
	var secret keychainSecret
	if err := json.Unmarshal([]byte(raw), &secret); err != nil {
		return keychainSecret{}, unreadableError(name, "but the entry there cannot be read")
	}
	return secret, nil
}

func writeKeychain(name string, cred Credential) error {
	data, err := json.Marshal(keychainSecret{
		Username: cred.Username, Password: cred.Password, WritePermission: cred.WritePermission,
	})
	if err != nil {
		return err
	}
	return keychain.Set(name, string(data))
}

// deleteKeychain removes a credential's keychain item. No keychain at all is
// not a failure: there is nothing here to orphan.
func deleteKeychain(name string) error {
	err := keychain.Delete(name)
	switch {
	case err == nil, stderrors.Is(err, keyring.ErrUnavailable):
		return nil
	case stderrors.Is(err, keyring.ErrLocked):
		return lockedError(name, "removed")
	}
	if _, still := keychain.Get(name); !still {
		return nil
	}
	return errors.New(
		fmt.Sprintf("Credential %q could not be removed from the OS keychain.", name),
		errors.FixableByHuman,
	).WithHint("It was left in place so it can still be found. Try again, or remove it with the keychain's own tool.")
}

func lockedError(name, verb string) *errors.QueryError {
	return errors.New(
		fmt.Sprintf("The OS keychain is locked, so credential %q cannot be %s.", name, verb),
		errors.FixableByHuman,
	).WithHint("Unlock the keychain and retry.")
}

func unreadableError(name, why string) *errors.QueryError {
	return errors.New(
		fmt.Sprintf("Credential %q is kept in the OS keychain, %s.", name, why),
		errors.FixableByHuman,
	).WithHint(fmt.Sprintf("Store it again: agent-sql credential add %s --form", name))
}
