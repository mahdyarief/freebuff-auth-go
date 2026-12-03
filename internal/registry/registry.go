package registry

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mahdyarief/freebuff-auth-go/internal/tokenstore"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const MaxCredentialsBytes int64 = 2 * 1024 * 1024

type Account struct {
	Key           string `json:"key"`
	UserID        string `json:"user_id"`
	Email         string `json:"email"`
	Name          string `json:"name"`
	Alias         string `json:"alias,omitempty"`
	ConfigDir     string `json:"config_dir"`
	Original      bool   `json:"original"`
	CreatedAtUnix uint64 `json:"created_at_unix,omitempty"`
}

type State struct {
	Version            int       `json:"version"`
	Accounts           []Account `json:"accounts"`
	Active             string    `json:"active,omitempty"`
	Previous           string    `json:"previous,omitempty"`
	OriginalDiscovered bool      `json:"original_discovered,omitempty"`
}

type Profile struct {
	ID     string
	UserID string
	Email  string
	Name   string
}

type Manager struct {
	Root        string
	OriginalDir string
}

func defaultState() State {
	return State{Version: 1, Accounts: []Account{}}
}

func HomeDir() (string, error) {
	h := os.Getenv("HOME")
	if h == "" {
		h = os.Getenv("USERPROFILE")
	}
	if h == "" || !filepath.IsAbs(h) {
		return "", fmt.Errorf("HOME (or USERPROFILE) must be set to an absolute directory")
	}
	return h, nil
}

func DefaultOriginalDir() (string, error) {
	if v := os.Getenv("FREEBUFF_CONFIG_DIR"); v != "" {
		if !filepath.IsAbs(v) {
			return "", fmt.Errorf("FREEBUFF_CONFIG_DIR must be an absolute path")
		}
		return v, nil
	}
	h, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".config", "manicode"), nil
}

// RootFromEnv is the freebuff-auth home: FREEBUFF_AUTH_HOME when set, else
// ~/.config/freebuff-auth. Every package that stores state under the home
// (registry, run records, caches) must resolve it here so they agree.
func RootFromEnv() (string, error) {
	var root string
	if v := os.Getenv("FREEBUFF_AUTH_HOME"); v != "" {
		root = v
	} else {
		h, err := HomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(h, ".config", "freebuff-auth")
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("FREEBUFF_AUTH_HOME must be an absolute path")
	}
	return root, nil
}

func FromEnv() (*Manager, error) {
	root, err := RootFromEnv()
	if err != nil {
		return nil, err
	}
	orig, err := DefaultOriginalDir()
	if err != nil {
		return nil, err
	}
	return &Manager{Root: root, OriginalDir: orig}, nil
}

func NewManager(root, originalDir string) (*Manager, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(originalDir) {
		return nil, fmt.Errorf("root and originalDir must be absolute")
	}
	return &Manager{Root: root, OriginalDir: originalDir}, nil
}

func (m *Manager) RegistryPath() string { return filepath.Join(m.Root, "accounts.json") }

func (m *Manager) EnsureRoot() error {
	if err := privateDir(m.Root); err != nil {
		return err
	}
	return privateDir(filepath.Join(m.Root, "profiles"))
}

func registeredDateTime(timestamp uint64) (time.Time, bool) {
	if timestamp == 0 {
		return time.Time{}, false
	}
	sec := int64(timestamp)
	if uint64(sec) != timestamp {
		return time.Time{}, false
	}
	return time.Unix(sec, 0).UTC(), true
}

func AddedAtISO(timestamp uint64) string {
	t, ok := registeredDateTime(timestamp)
	if !ok {
		return ""
	}
	return t.Format(time.RFC3339)
}

func AddedAtDate(timestamp uint64) string {
	t, ok := registeredDateTime(timestamp)
	if !ok {
		return "unknown"
	}
	return t.Local().Format("2006-01-02")
}

func AddedAtLocal(timestamp uint64) string {
	t, ok := registeredDateTime(timestamp)
	if !ok {
		return "unknown"
	}
	return t.Local().Format("2006-01-02 15:04 -07:00")
}

func Sanitize(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r < 32 || r == 127 {
			b.WriteRune(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func newUUID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	h := hex.EncodeToString(buf[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32]), nil
}

func validateAlias(alias string) error {
	if alias == "" {
		return nil
	}
	if strings.TrimSpace(alias) != alias || len(alias) > 64 || alias == "-" {
		return fmt.Errorf("alias must be 1-64 characters, no controls, no surrounding spaces or numeric-only aliases")
	}
	if _, err := strconv.Atoi(alias); err == nil {
		return fmt.Errorf("alias must be 1-64 characters, no controls, no surrounding spaces or numeric-only aliases")
	}
	for _, r := range alias {
		if r < 32 || r == 127 {
			return fmt.Errorf("alias must be 1-64 characters, no controls, no surrounding spaces or numeric-only aliases")
		}
	}
	return nil
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o700); err != nil {
			return fmt.Errorf("chmod %s: %w", path, err)
		}
	}
	return nil
}

func writeSecureFile(path string, content []byte) error {
	parent := filepath.Dir(path)
	if parent == "" || parent == "." {
		return fmt.Errorf("no parent directory for %s", path)
	}
	if err := privateDir(parent); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if runtime.GOOS != "windows" {
		_ = f.Chmod(0o600)
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if d, err := os.Open(parent); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}

// useTokenStore reports whether tokens go through internal/tokenstore: always
// on Windows (Credential Manager) and macOS (Keychain), and everywhere when the
// file backend is forced (tests, sandbox). Linux keeps the secret-tool path
// below because it must write Bun.secrets' schema for Freebuff to read it back.
func useTokenStore() bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin" || os.Getenv("FREEBUFF_AUTH_STORAGE") == "file"
}

func getKeychainToken(credPath string) (string, bool) {
	if useTokenStore() {
		store, err := tokenstore.ResolveStore()
		if err != nil {
			return "", false
		}
		tok, ok, err := store.Get(credPath)
		if err != nil || !ok || strings.TrimSpace(tok) == "" {
			return "", false
		}
		return strings.TrimSpace(tok), true
	}
	args := []string{"lookup", "service", "freebuff-cli", "account", credPath}
	cmd, err := exec.LookPath("secret-tool")
	if cmd == "" {
		return "", false
	}
	out, err := exec.Command(cmd, args...).Output()
	if err != nil {
		return "", false
	}
	token := strings.TrimSpace(string(out))
	if token == "" {
		return "", false
	}
	return token, true
}

func setKeychainToken(credPath, token string) error {
	if useTokenStore() {
		store, err := tokenstore.ResolveStore()
		if err != nil {
			return err
		}
		return store.Set(credPath, token)
	}
	bin := "secret-tool"
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("secret-tool is not installed; cannot store token in the OS keychain")
	}
	cmd := exec.Command(bin, "store", "--label=freebuff-cli/"+credPath, "service", "freebuff-cli", "account", credPath, "xdg:schema", "com.oven-sh.bun.Secret")
	cmd.Stdin = strings.NewReader(token)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("secret-tool exited with status: %w", err)
	}
	return nil
}

// profileToken returns the token Freebuff itself would use for credPath: the
// authToken in the file when there is one, otherwise the OS credential item
// (Freebuff's tokenStore "keychain"). The order matters: Freebuff reads the
// file first, so a stale credential item must not win over it.
func profileToken(credPath string) (string, bool) {
	if tok, ok := fileToken(credPath); ok {
		return tok, true
	}
	return getKeychainToken(credPath)
}

// fileToken reads default.authToken from a credentials.json.
func fileToken(credPath string) (string, bool) {
	content, err := os.ReadFile(credPath)
	if err != nil {
		return "", false
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(content, &root); err != nil {
		return "", false
	}
	raw, ok := root["default"]
	if !ok {
		return "", false
	}
	var prof map[string]json.RawMessage
	if err := json.Unmarshal(raw, &prof); err != nil {
		return "", false
	}
	var token string
	if err := json.Unmarshal(prof["authToken"], &token); err != nil || token == "" {
		return "", false
	}
	return token, true
}

func ReadProfile(dir string) (*Profile, error) {
	path := filepath.Join(dir, "credentials.json")
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if info.Size() > MaxCredentialsBytes {
		return nil, fmt.Errorf("credentials file exceeds 2 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxCredentialsBytes+1))
	if err != nil {
		return nil, err
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("invalid JSON in %s", path)
	}
	raw, ok := root["default"]
	if !ok {
		return nil, nil
	}
	var prof map[string]json.RawMessage
	if err := json.Unmarshal(raw, &prof); err != nil {
		return nil, fmt.Errorf("invalid JSON in %s", path)
	}
	str := func(key string) string {
		var v string
		_ = json.Unmarshal(prof[key], &v)
		return v
	}
	id, email, userID := str("id"), str("email"), str("user_id")
	fingerprints := str("fingerprintId") != "" && str("fingerprintHash") != ""
	hasToken := str("authToken") != "" || str("tokenStore") == "keychain"
	if id == "" || email == "" || !hasToken || !fingerprints {
		return nil, fmt.Errorf("freebuff default profile lacks required login fields in %s", path)
	}
	if len(id) > 512 || len(email) > 512 {
		return nil, fmt.Errorf("invalid freebuff profile identifier size")
	}
	return &Profile{ID: id, UserID: userID, Email: email, Name: str("name")}, nil
}

func verifyProfile(account Account) error {
	live, err := ReadProfile(account.ConfigDir)
	if err != nil {
		return err
	}
	if live == nil {
		return fmt.Errorf("profile %s no longer has credentials.json", Sanitize(account.Email))
	}
	if live.ID != account.UserID {
		return fmt.Errorf("profile %s now belongs to a different account", Sanitize(account.Email))
	}
	return nil
}

func (m *Manager) IsValid(a Account) bool { return verifyProfile(a) == nil }

func VerifyProfile(a Account) error { return verifyProfile(a) }

func readState(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return defaultState(), nil
		}
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("invalid account registry JSON; original file was not overwritten")
	}
	if st.Accounts == nil {
		st.Accounts = []Account{}
	}
	return st, nil
}

func writeState(path string, st *State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	parent := filepath.Dir(path)
	if err := privateDir(parent); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if runtime.GOOS != "windows" {
		_ = f.Chmod(0o600)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if d, err := os.Open(parent); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}

func (m *Manager) List() (State, error) {
	if err := m.EnsureRoot(); err != nil {
		return State{}, err
	}
	return readState(m.RegistryPath())
}

func ReadState(path string) (State, error) {
	return readState(path)
}

func WriteState(path string, st *State) error {
	return writeState(path, st)
}

func (m *Manager) Edit(op func(*State) error) error {
	if err := m.EnsureRoot(); err != nil {
		return err
	}
	lock, err := acquireLock(filepath.Join(m.Root, ".accounts.lock"))
	if err != nil {
		return fmt.Errorf("opening account registry lock: %w", err)
	}
	defer lock.Release()

	state, err := readState(m.RegistryPath())
	if err != nil {
		return err
	}
	if state.Version != 1 {
		return fmt.Errorf("unsupported account registry version %d", state.Version)
	}
	if err := m.AutoBackup(); err != nil {
		return fmt.Errorf("backup registry: %w", err)
	}
	m.migrateOriginal(&state)
	if err := op(&state); err != nil {
		return err
	}
	return writeState(m.RegistryPath(), &state)
}

func (m *Manager) migrateOriginal(state *State) {
	for i := range state.Accounts {
		a := &state.Accounts[i]
		if a.ConfigDir == m.OriginalDir {
			a.ConfigDir = m.snapshotOriginal(a.Key)
		}
	}
	if !state.OriginalDiscovered {
		state.OriginalDiscovered = true
		if prof, err := ReadProfile(m.OriginalDir); err == nil && prof != nil {
			key, err := newUUID()
			if err == nil {
				dir := m.snapshotOriginal(key)
				if _, err := register(state, *prof, dir, true, ""); err != nil {
					// Non-fatal: registration from migrateOriginal should not block the rest
				}
			}
		}
	}
}

func (m *Manager) snapshotOriginal(key string) string {
	dir := filepath.Join(m.Root, "profiles", key)
	_ = privateDir(dir)
	_ = copyIfExists(filepath.Join(m.OriginalDir, "credentials.json"), filepath.Join(dir, "credentials.json"))
	_ = copyIfExists(filepath.Join(m.OriginalDir, "settings.json"), filepath.Join(dir, "settings.json"))
	if tok, ok := profileToken(filepath.Join(m.OriginalDir, "credentials.json")); ok {
		_ = setKeychainToken(filepath.Join(dir, "credentials.json"), tok)
	}
	return dir
}

func copyIfExists(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

func (m *Manager) SyncAccountToLive(account Account) error {
	if account.ConfigDir == m.OriginalDir {
		return nil
	}
	if err := privateDir(m.OriginalDir); err != nil {
		return err
	}
	srcCred := filepath.Join(account.ConfigDir, "credentials.json")
	dstCred := filepath.Join(m.OriginalDir, "credentials.json")
	if data, err := os.ReadFile(srcCred); err == nil {
		if tok, ok := profileToken(srcCred); ok {
			_ = setKeychainToken(dstCred, tok)
			if out, err := withAuthToken(data, tok); err == nil {
				data = out
			}
		}
		if err := writeSecureFile(dstCred, data); err != nil {
			return err
		}
	}
	_ = copyIfExists(filepath.Join(account.ConfigDir, "settings.json"), filepath.Join(m.OriginalDir, "settings.json"))
	// device-key.json and analytics-id.json are the device identity. Copying
	// them to the live dir would make the active account run with another
	// profile's device, which is exactly the shared-allowance bug.
	return nil
}

func (m *Manager) SaveLiveToAccount(account Account) error {
	if account.ConfigDir == m.OriginalDir {
		return nil
	}
	liveCred := filepath.Join(m.OriginalDir, "credentials.json")
	if _, err := os.Stat(liveCred); err != nil {
		return nil
	}
	prof, err := ReadProfile(m.OriginalDir)
	if err != nil || prof == nil || prof.ID != account.UserID {
		return nil
	}
	if err := privateDir(account.ConfigDir); err != nil {
		return err
	}
	dstCred := filepath.Join(account.ConfigDir, "credentials.json")
	_ = copyIfExists(liveCred, dstCred)
	if tok, ok := profileToken(liveCred); ok {
		_ = setKeychainToken(dstCred, tok)
		if data, err := os.ReadFile(dstCred); err == nil {
			if out, err := withAuthToken(data, tok); err == nil {
				_ = writeSecureFile(dstCred, out)
			}
		}
	}
	_ = copyIfExists(filepath.Join(m.OriginalDir, "settings.json"), filepath.Join(account.ConfigDir, "settings.json"))
	// Leave the account's own device identity alone: the live dir may belong
	// to another account, and copying its identity would pool the two.
	return nil
}

func withAuthToken(data []byte, token string) ([]byte, error) {
	var val map[string]json.RawMessage
	if err := json.Unmarshal(data, &val); err != nil {
		return nil, err
	}
	rawDef, ok := val["default"]
	if !ok {
		return nil, fmt.Errorf("missing default profile")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(rawDef, &obj); err != nil {
		return nil, err
	}
	tokJSON, _ := json.Marshal(token)
	obj["authToken"] = tokJSON
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	val["default"] = b
	return json.MarshalIndent(val, "", "  ")
}

func Register(state *State, profile Profile, dir string, original bool, alias string) (Account, error) {
	if err := validateAlias(alias); err != nil {
		return Account{}, err
	}
	for i := range state.Accounts {
		a := state.Accounts[i]
		// Same directory, the live/original slot, or the same Freebuff user:
		// re-registering must update the entry, never append a duplicate.
		if a.ConfigDir == dir || (original && a.Original) || (profile.ID != "" && a.UserID == profile.ID) {
			if alias != "" {
				if collision(state, i, alias) {
					return Account{}, fmt.Errorf("alias collides with another account identifier")
				}
			}
			existing := &state.Accounts[i]
			existing.UserID = profile.ID
			existing.Email = profile.Email
			existing.Name = profile.Name
			existing.ConfigDir = dir
			if alias != "" {
				existing.Alias = alias
			}
			account := *existing
			old := state.Active
			state.Active = account.Key
			if old != account.Key {
				state.Previous = old
			}
			return account, nil
		}
	}
	if alias != "" && collision(state, -1, alias) {
		return Account{}, fmt.Errorf("alias collides with another account identifier")
	}
	key, err := newUUID()
	if err != nil {
		return Account{}, err
	}
	account := Account{
		Key:           key,
		UserID:        profile.ID,
		Email:         profile.Email,
		Name:          profile.Name,
		Alias:         alias,
		ConfigDir:     dir,
		Original:      original,
		CreatedAtUnix: uint64(time.Now().Unix()),
	}
	old := state.Active
	state.Active = account.Key
	if old != account.Key {
		state.Previous = old
	}
	state.Accounts = append(state.Accounts, account)
	return account, nil
}

func collision(state *State, skip int, alias string) bool {
	for i, a := range state.Accounts {
		if i == skip {
			continue
		}
		if strings.EqualFold(a.Alias, alias) || strings.EqualFold(a.Email, alias) || a.UserID == alias || a.Key == alias {
			return true
		}
	}
	return false
}

func ResolveIndex(state *State, query string) (int, error) {
	if query == "-" {
		if state.Previous == "" {
			return -1, fmt.Errorf("no previously active account")
		}
		for i, a := range state.Accounts {
			if a.Key == state.Previous {
				return i, nil
			}
		}
		return -1, fmt.Errorf("previously active account no longer exists")
	}
	if n, err := strconv.Atoi(query); err == nil {
		if n > 0 && n <= len(state.Accounts) {
			return n - 1, nil
		}
		return -1, fmt.Errorf("invalid account number: %d", n)
	}
	var matches []int
	for i, a := range state.Accounts {
		if a.Key == query || a.UserID == query || strings.EqualFold(a.Email, query) || strings.EqualFold(a.Alias, query) {
			matches = append(matches, i)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return -1, fmt.Errorf("no account matches: %s", Sanitize(query))
	default:
		return -1, fmt.Errorf("ambiguous account query: %s (use a row number)", Sanitize(query))
	}
}

// ReadToken returns the stored auth token for a profile directory. It checks
// the OS keychain first (as Freebuff does) and falls back to credentials.json.
// Callers must never print or log the result.
func ReadToken(configDir string) (string, bool) {
	return profileToken(filepath.Join(configDir, "credentials.json"))
}
