package credential

import (
	"bytes"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	keyring "github.com/shhac/lib-agent-keyring"

	"github.com/shhac/agent-sql/internal/errors"
	"github.com/shhac/agent-sql/internal/testutil"
)

// TestStore_Headless_FileFallback exercises the real credential-WRITE path
// non-interactively. Setting the per-CLI keychain opt-out (derived by
// lib-agent-cli from the "app.paulie.agent-sql" service) makes the keychain
// backend report unavailable, so Store deterministically takes the 0600 file
// fallback on every platform — including darwin, where it would otherwise reach
// the `security` CLI and its GUI prompt. This is the connection-credential write
// path that previously could only be tested by chance on non-macOS runners.
func TestStore_Headless_FileFallback(t *testing.T) {
	testutil.IsolateConfig(t)

	cred := Credential{Username: "alice", Password: "s3cr3t", WritePermission: true}
	storage, err := Store("headless-write", cred)
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}
	if storage != "file" {
		t.Fatalf("storage = %q, want \"file\" (keychain opt-out should force the file path)", storage)
	}

	info, err := os.Stat(credentialsPath())
	if err != nil {
		t.Fatalf("credentials file not written: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("credentials mode = %o, want 0600", mode)
	}

	// File fallback must store the secret in the file itself, not the keychain.
	data, err := os.ReadFile(credentialsPath())
	if err != nil {
		t.Fatalf("ReadFile(credentialsPath) error = %v", err)
	}
	if strings.Contains(string(data), "__KEYCHAIN__") {
		t.Fatalf("credentials index used keychain sentinels despite opt-out: %s", data)
	}

	got := mustGet(t, "headless-write")
	if got == nil {
		t.Fatal("Get() returned nil after file-fallback Store")
	}
	if got.Username != "alice" || got.Password != "s3cr3t" {
		t.Errorf("round-trip = %q/%q, want alice/s3cr3t", got.Username, got.Password)
	}
	if !got.WritePermission {
		t.Error("WritePermission not round-tripped")
	}

	if err := Remove("headless-write"); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if got := mustGet(t, "headless-write"); got != nil {
		t.Errorf("credential still present after Remove: %+v", got)
	}
}

func TestStoreAndGetRoundTrip(t *testing.T) {
	testutil.IsolateConfig(t)

	cred := Credential{
		Username:        "alice",
		Password:        "secret123",
		WritePermission: false,
	}

	storage, err := Store("test-cred", cred)
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}
	// In CI or non-macOS, storage may be "file"; on macOS it may be "keychain"
	if storage != "file" && storage != "keychain" {
		t.Errorf("storage = %q, want file or keychain", storage)
	}

	got := mustGet(t, "test-cred")
	if got == nil {
		t.Fatal("Get() returned nil")
	}
	if got.Username != "alice" {
		t.Errorf("Username = %q, want alice", got.Username)
	}
	if got.Password != "secret123" {
		t.Errorf("Password = %q, want secret123", got.Password)
	}
	if got.WritePermission != false {
		t.Errorf("WritePermission = %v, want false", got.WritePermission)
	}
}

func TestWritePermissionPreservation(t *testing.T) {
	testutil.IsolateConfig(t)

	cred := Credential{
		Username:        "bob",
		Password:        "pass",
		WritePermission: true,
	}
	if _, err := Store("write-cred", cred); err != nil {
		t.Fatalf("Store() error = %v", err)
	}

	got := mustGet(t, "write-cred")
	if got == nil {
		t.Fatal("Get() returned nil")
	}
	if !got.WritePermission {
		t.Error("WritePermission should be true, got false")
	}
}

func TestGetNotFound(t *testing.T) {
	testutil.IsolateConfig(t)

	got := mustGet(t, "nonexistent")
	if got != nil {
		t.Errorf("Get(nonexistent) = %v, want nil", got)
	}
}

func TestRemoveExisting(t *testing.T) {
	testutil.IsolateConfig(t)

	if _, err := Store("to-remove", Credential{Username: "u", Password: "p"}); err != nil {
		t.Fatal(err)
	}

	if err := Remove("to-remove"); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}

	if got := mustGet(t, "to-remove"); got != nil {
		t.Error("credential should be removed")
	}
}

func TestRemoveNonExisting(t *testing.T) {
	testutil.IsolateConfig(t)

	err := Remove("does-not-exist")
	if err == nil {
		t.Fatal("Remove(nonexistent) should return error")
	}

	nfe, ok := err.(*NotFoundError)
	if !ok {
		t.Fatalf("error type = %T, want *NotFoundError", err)
	}
	if nfe.Name != "does-not-exist" {
		t.Errorf("NotFoundError.Name = %q, want does-not-exist", nfe.Name)
	}
}

func TestList(t *testing.T) {
	testutil.IsolateConfig(t)

	// Empty initially
	names := List()
	if len(names) != 0 {
		t.Errorf("List() = %v, want empty", names)
	}

	Store("cred-a", Credential{Username: "a", Password: "pa"})
	Store("cred-b", Credential{Username: "b", Password: "pb"})

	names = List()
	if len(names) != 2 {
		t.Fatalf("List() len = %d, want 2", len(names))
	}

	found := map[string]bool{}
	for _, n := range names {
		found[n] = true
	}
	if !found["cred-a"] || !found["cred-b"] {
		t.Errorf("List() = %v, want [cred-a cred-b]", names)
	}
}

// TestConcurrentStoresDoNotLoseEntries is the regression test for the
// lost-update race: Store used to Read the whole index, mutate its in-memory
// copy, and os.WriteFile it back with no lock, so two concurrent writers each
// built their write from a snapshot taken before the other landed and the
// loser's entry vanished. Forcing the keychain opt-out routes every writer
// down the file-backed path deterministically, so this exercises the real
// index file rather than a keychain double.
func TestConcurrentStoresDoNotLoseEntries(t *testing.T) {
	testutil.IsolateConfig(t)

	const writers = 20
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprintf("conn-%02d", i)
			cred := Credential{Username: fmt.Sprintf("user-%02d", i), Password: fmt.Sprintf("pass-%02d", i)}
			if _, err := Store(name, cred); err != nil {
				t.Errorf("Store(%s): %v", name, err)
			}
		}(i)
	}
	wg.Wait()

	names := List()
	if len(names) != writers {
		t.Fatalf("List() len = %d, want %d — concurrent writers lost entries", len(names), writers)
	}

	for i := range writers {
		name := fmt.Sprintf("conn-%02d", i)
		got := mustGet(t, name)
		if got == nil {
			t.Errorf("%s was lost from the index", name)
			continue
		}
		if got.Username != fmt.Sprintf("user-%02d", i) {
			t.Errorf("%s round-tripped as %q", name, got.Username)
		}
	}
}

func TestNotFoundErrorMessage(t *testing.T) {
	err := &NotFoundError{Name: "missing"}
	want := "Credential not found: missing"
	if err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
}

func mustGet(t *testing.T, name string) *Credential {
	t.Helper()
	cred, err := Get(name)
	if err != nil {
		t.Fatalf("Get(%q): %v", name, err)
	}
	return cred
}

// fakeKeychain stands in for the OS keychain so its failure modes can be
// reached: locked, refusing a write, or holding something unreadable.
type fakeKeychain struct {
	status  keyring.Status
	items   map[string]string
	setErr  error
	delErr  error
	deleted []string
}

func useKeychain(t *testing.T, fake *fakeKeychain) *fakeKeychain {
	t.Helper()
	testutil.IsolateConfig(t)
	if fake.items == nil {
		fake.items = map[string]string{}
	}
	original := keychain
	keychain = fake
	t.Cleanup(func() { keychain = original })
	return fake
}

func (f *fakeKeychain) Status() keyring.Status { return f.status }

func (f *fakeKeychain) Get(account string) (string, bool) {
	if f.status != keyring.Ready {
		return "", false
	}
	secret, ok := f.items[account]
	return secret, ok
}

func (f *fakeKeychain) Set(account, secret string) error {
	if err := f.refusal(); err != nil {
		return err
	}
	if f.setErr != nil {
		return f.setErr
	}
	f.items[account] = secret
	return nil
}

func (f *fakeKeychain) Delete(account string) error {
	if err := f.refusal(); err != nil {
		return err
	}
	if f.delErr != nil {
		return f.delErr
	}
	delete(f.items, account)
	f.deleted = append(f.deleted, account)
	return nil
}

func (f *fakeKeychain) refusal() error {
	switch f.status {
	case keyring.Locked:
		return keyring.ErrLocked
	case keyring.Unavailable:
		return keyring.ErrUnavailable
	}
	return nil
}

func indexOnDisk(t *testing.T) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(credentialsPath())
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	var index map[string]map[string]any
	if err := json.Unmarshal(raw, &index); err != nil {
		t.Fatalf("parse index: %v", err)
	}
	return index
}

// The two stored shapes are what an older or newer binary on the same machine
// reads, so they are pinned byte for byte.
func TestStoredShapes(t *testing.T) {
	fake := useKeychain(t, &fakeKeychain{status: keyring.Ready})
	cred := Credential{Username: "alice", Password: "s3cr3t", WritePermission: true}
	storage, err := Store("prod", cred)
	if err != nil || storage != StorageKeychain {
		t.Fatalf("Store = %q, %v; want keychain", storage, err)
	}

	if got, want := fake.items["prod"], `{"username":"alice","password":"s3cr3t","writePermission":true}`; got != want {
		t.Errorf("keychain item = %s\nwant            %s", got, want)
	}
	raw, _ := os.ReadFile(credentialsPath())
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatal(err)
	}
	want := `{"prod":{"username":"__KEYCHAIN__","password":"__KEYCHAIN__","writePermission":true,"keychainManaged":true}}`
	if compact.String() != want {
		t.Errorf("index = %s\nwant    %s", compact.String(), want)
	}

	got := mustGet(t, "prod")
	if *got != cred {
		t.Errorf("Get = %+v, want %+v", *got, cred)
	}
}

// A secret that cannot be read must never come back as the placeholder: a
// driver would send "__KEYCHAIN__" as the password and report a wrong login.
func TestGetRefusesAnUnreadableKeychainSecret(t *testing.T) {
	stored := `{"username":"alice","password":"s3cr3t","writePermission":false}`
	tests := []struct {
		name     string
		status   keyring.Status
		items    map[string]string
		wantText string
	}{
		{"keychain locked", keyring.Locked, map[string]string{"prod": stored}, "locked"},
		{"no keychain on this host", keyring.Unavailable, nil, "no OS keychain is available"},
		{"item missing", keyring.Ready, nil, "it is not there"},
		{"item corrupt", keyring.Ready, map[string]string{"prod": "not json"}, "cannot be read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := useKeychain(t, &fakeKeychain{status: keyring.Ready})
			if _, err := Store("prod", Credential{Username: "alice", Password: "s3cr3t"}); err != nil {
				t.Fatal(err)
			}
			fake.status, fake.items = tt.status, tt.items

			cred, err := Get("prod")
			if cred != nil {
				t.Fatalf("Get returned %+v alongside the failure", *cred)
			}
			var qerr *errors.QueryError
			if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByHuman {
				t.Fatalf("err = %v, want a human-fixable error", err)
			}
			if !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("err = %q, want it to mention %q", err, tt.wantText)
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Error("the error carries the password")
			}
		})
	}
}

func TestStoreWithAKeychainThatCannotTakeIt(t *testing.T) {
	t.Run("locked is refused, nothing written", func(t *testing.T) {
		useKeychain(t, &fakeKeychain{status: keyring.Locked})
		_, err := Store("prod", Credential{Username: "alice", Password: "s3cr3t"})
		var qerr *errors.QueryError
		if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByHuman {
			t.Fatalf("err = %v, want a human-fixable refusal", err)
		}
		if Exists("prod") {
			t.Error("a credential was indexed despite the refusal")
		}
	})
	t.Run("a failing write falls back to the file and clears the old item", func(t *testing.T) {
		fake := useKeychain(t, &fakeKeychain{status: keyring.Ready})
		if _, err := Store("prod", Credential{Username: "alice", Password: "old"}); err != nil {
			t.Fatal(err)
		}
		fake.setErr = stderrors.New("write refused")

		storage, err := Store("prod", Credential{Username: "alice", Password: "new"})
		if err != nil || storage != StorageFile {
			t.Fatalf("Store = %q, %v; want the file fallback", storage, err)
		}
		if _, stale := fake.items["prod"]; stale {
			t.Error("the previous keychain item was left beside the plaintext copy")
		}
		if got := mustGet(t, "prod"); got.Password != "new" {
			t.Errorf("Password = %q, want new", got.Password)
		}
		if entry := indexOnDisk(t)["prod"]; entry["keychainManaged"] != nil {
			t.Errorf("index still says keychain-managed: %v", entry)
		}
	})
	t.Run("no keychain stores to the file", func(t *testing.T) {
		useKeychain(t, &fakeKeychain{status: keyring.Unavailable})
		storage, err := Store("prod", Credential{Username: "alice", Password: "s3cr3t"})
		if err != nil || storage != StorageFile {
			t.Fatalf("Store = %q, %v; want file", storage, err)
		}
	})
}

// Removing the index entry while the secret stays would orphan it: nothing
// would be left to find or delete it by.
func TestRemoveKeepsTheEntryWhenTheSecretCannotBeDeleted(t *testing.T) {
	tests := []struct {
		name       string
		breakIt    func(*fakeKeychain)
		wantRemove bool
	}{
		{"locked keychain", func(f *fakeKeychain) { f.status = keyring.Locked }, false},
		{"delete fails and the item is still there", func(f *fakeKeychain) { f.delErr = stderrors.New("denied") }, false},
		{"delete fails but the item is already gone", func(f *fakeKeychain) {
			f.delErr = stderrors.New("not found")
			delete(f.items, "prod")
		}, true},
		{"no keychain on this host", func(f *fakeKeychain) { f.status = keyring.Unavailable }, true},
		{"healthy keychain", func(*fakeKeychain) {}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := useKeychain(t, &fakeKeychain{status: keyring.Ready})
			if _, err := Store("prod", Credential{Username: "alice", Password: "s3cr3t"}); err != nil {
				t.Fatal(err)
			}
			tt.breakIt(fake)

			err := Remove("prod")
			if removed := err == nil; removed != tt.wantRemove {
				t.Fatalf("Remove err = %v, want removed = %v", err, tt.wantRemove)
			}
			if Exists("prod") == tt.wantRemove {
				t.Errorf("index entry present = %v after Remove", Exists("prod"))
			}
		})
	}
}

func TestDescribeAndExistsNeverReadTheKeychain(t *testing.T) {
	fake := useKeychain(t, &fakeKeychain{status: keyring.Ready})
	if _, err := Store("prod", Credential{Username: "alice", Password: "s3cr3t", WritePermission: true}); err != nil {
		t.Fatal(err)
	}
	fake.status = keyring.Locked

	if !Exists("prod") || Exists("other") {
		t.Error("Exists disagrees with the index")
	}
	summary, ok := Describe("prod")
	if !ok || summary.Storage != StorageKeychain || !summary.WritePermission {
		t.Errorf("Describe = %+v, %v", summary, ok)
	}
}

// An index written by an earlier version, with plaintext values and no
// keychain flag, still resolves.
func TestGetReadsAPlaintextEntryFromAnOlderVersion(t *testing.T) {
	useKeychain(t, &fakeKeychain{status: keyring.Ready})
	legacy := `{"old":{"username":"bob","password":"pw","writePermission":true}}`
	if err := os.WriteFile(credentialsPath(), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	got := mustGet(t, "old")
	if *got != (Credential{Username: "bob", Password: "pw", WritePermission: true}) {
		t.Errorf("Get = %+v", *got)
	}
}
