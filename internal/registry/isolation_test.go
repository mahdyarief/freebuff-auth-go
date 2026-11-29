package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func writeCreds(t *testing.T, dir, userID, token string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"default":{"id":"` + userID + `","email":"` + userID + `@x.test","fingerprintId":"fp","fingerprintHash":"fh","tokenStore":"keychain"}}`
	if token != "" {
		body = `{"default":{"id":"` + userID + `","email":"` + userID + `@x.test","fingerprintId":"fp","fingerprintHash":"fh","authToken":"` + token + `"}}`
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func isolatedManager(t *testing.T) *Manager {
	t.Helper()
	t.Setenv("FREEBUFF_AUTH_STORAGE", "file")
	t.Setenv("FREEBUFF_AUTH_STORE_DIR", t.TempDir())
	root := t.TempDir()
	return &Manager{Root: root, OriginalDir: filepath.Join(root, "live")}
}

// The bug this guards against: login seeded the new profile with the live
// profile's credentials and keychain token, so every account logged in after
// the first one signed in as whoever was live.
func TestNewLoginProfile_CopiesNothingFromLive(t *testing.T) {
	m := isolatedManager(t)
	writeCreds(t, m.OriginalDir, "live-user", "")
	if err := setKeychainToken(filepath.Join(m.OriginalDir, "credentials.json"), "live-token"); err != nil {
		t.Fatal(err)
	}
	// A credential item left over for the same folder must be cleared too.
	stale := filepath.Join(m.Root, "profiles", "login-x", "credentials.json")
	if err := setKeychainToken(stale, "stale-token"); err != nil {
		t.Fatal(err)
	}

	dir, err := m.NewLoginProfile("login-x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.json")); !os.IsNotExist(err) {
		t.Fatal("a login profile must not start with the live credentials")
	}
	if tok, ok := ReadToken(dir); ok {
		t.Fatalf("a login profile must start without a token, got one (len %d)", len(tok))
	}
}

func TestProfileToken_FileTokenWinsOverACredentialItem(t *testing.T) {
	isolatedManager(t)
	dir := t.TempDir()
	writeCreds(t, dir, "u2", "file-token-u2")
	if err := setKeychainToken(filepath.Join(dir, "credentials.json"), "other-account"); err != nil {
		t.Fatal(err)
	}
	if tok, _ := ReadToken(dir); tok != "file-token-u2" {
		t.Fatal("Freebuff reads the file token first; so must freebuff-auth")
	}
	writeCreds(t, dir, "u2", "") // tokenStore keychain, no file token
	if tok, _ := ReadToken(dir); tok != "other-account" {
		t.Fatal("without a file token the credential item is used")
	}
}

func TestCopyProfile_UsesTheSourcesOwnToken(t *testing.T) {
	m := isolatedManager(t)
	writeCreds(t, m.OriginalDir, "live-user", "live-token")
	src := t.TempDir()
	writeCreds(t, src, "u3", "")
	if err := setKeychainToken(filepath.Join(src, "credentials.json"), "token-u3"); err != nil {
		t.Fatal(err)
	}
	dir, err := m.CopyProfile(src, "import-u3")
	if err != nil {
		t.Fatal(err)
	}
	if tok, _ := ReadToken(dir); tok != "token-u3" {
		t.Fatal("import must copy the source profile, never the live one")
	}
	prof, _ := ReadProfile(dir)
	if prof == nil || prof.ID != "u3" {
		t.Fatalf("imported profile = %+v", prof)
	}
}

func TestResetLogin_RestoreAndCommit(t *testing.T) {
	isolatedManager(t)
	dir := t.TempDir()
	writeCreds(t, dir, "u4", "")
	cred := filepath.Join(dir, "credentials.json")
	if err := setKeychainToken(cred, "wrong-token"); err != nil {
		t.Fatal(err)
	}
	restore, commit, err := ResetLogin(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadToken(dir); ok {
		t.Fatal("after a reset the profile must be signed out")
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if tok, _ := ReadToken(dir); tok != "wrong-token" {
		t.Fatal("restore must bring the previous login back when the new one fails")
	}

	_, commit, _ = ResetLogin(dir)
	writeCreds(t, dir, "u4", "new-token") // what a successful login writes
	commit()
	if tok, _ := ReadToken(dir); tok != "new-token" {
		t.Fatal("commit keeps the new login")
	}
	if _, err := os.Stat(cred + ".relogin-backup"); !os.IsNotExist(err) {
		t.Fatal("commit removes the backup")
	}
}

func TestSharedLogins(t *testing.T) {
	isolatedManager(t)
	var accs []Account
	for i, tok := range []string{"t1", "t1", "t2", "t1", ""} {
		dir := t.TempDir()
		writeCreds(t, dir, "u", tok)
		accs = append(accs, Account{Key: string(rune('a' + i)), ConfigDir: dir})
	}
	groups := SharedLogins(accs)
	if len(groups) != 1 || len(groups[0]) != 3 || groups[0][0] != 0 || groups[0][2] != 3 {
		t.Fatalf("groups = %v, want [[0 1 3]]", groups)
	}
}

func TestDiscardLoginProfile_OnlyLoginFolders(t *testing.T) {
	m := isolatedManager(t)
	dir, err := m.NewLoginProfile("login-y")
	if err != nil {
		t.Fatal(err)
	}
	writeCreds(t, dir, "u5", "")
	cred := filepath.Join(dir, "credentials.json")
	if err := setKeychainToken(cred, "half-done"); err != nil {
		t.Fatal(err)
	}
	if err := m.DiscardLoginProfile(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("the folder must be gone")
	}
	if _, ok := getKeychainToken(cred); ok {
		t.Fatal("the credential item must be gone")
	}
	other := filepath.Join(m.Root, "profiles", "3021e928")
	_ = os.MkdirAll(other, 0o700)
	if err := m.DiscardLoginProfile(other); err == nil {
		t.Fatal("must refuse a folder that is not a login profile")
	}
	if err := m.DiscardLoginProfile(t.TempDir()); err == nil {
		t.Fatal("must refuse a folder outside profiles/")
	}
}

func TestProbeTokenStore(t *testing.T) {
	m := isolatedManager(t)
	if err := ProbeTokenStore(m.Root); err != nil {
		t.Fatal(err)
	}
	if _, ok := getKeychainToken(filepath.Join(m.Root, ".doctor-probe", "credentials.json")); ok {
		t.Fatal("the probe must clean up after itself")
	}
}

func TestLeftovers(t *testing.T) {
	m := isolatedManager(t)
	used := filepath.Join(m.Root, "profiles", "login-used")
	writeCreds(t, used, "u6", "t")
	old := filepath.Join(m.Root, "profiles", "removed-account")
	writeCreds(t, old, "u7", "t")
	empty, _ := m.NewLoginProfile("login-failed")
	_ = os.MkdirAll(filepath.Join(m.Root, "profiles", ".hidden"), 0o700)

	got := m.Leftovers(State{Accounts: []Account{{Key: "k", ConfigDir: used}}})
	if len(got) != 2 {
		t.Fatalf("leftovers = %+v", got)
	}
	for _, lo := range got {
		switch lo.Dir {
		case empty:
			if !lo.Empty || lo.HasLogin {
				t.Fatalf("failed login = %+v", lo)
			}
		case old:
			if lo.Empty || !lo.HasLogin {
				t.Fatalf("removed account = %+v", lo)
			}
		default:
			t.Fatalf("unexpected leftover %s", lo.Dir)
		}
	}
}

func TestRecoverRelogin(t *testing.T) {
	isolatedManager(t)
	dir := t.TempDir()
	acc := Account{Key: "k", UserID: "u8", ConfigDir: dir}
	writeCreds(t, dir, "u8", "old")
	// Interrupted after the old login was moved aside.
	if err := os.Rename(filepath.Join(dir, "credentials.json"), ReloginBackupPath(dir)); err != nil {
		t.Fatal(err)
	}
	if did, err := RecoverRelogin(acc); err != nil || did != "restored" {
		t.Fatalf("did=%q err=%v", did, err)
	}
	if tok, _ := ReadToken(dir); tok != "old" {
		t.Fatal("the previous login must be back")
	}
	// Interrupted after the new login succeeded.
	writeCreds(t, dir, "u8", "new")
	if err := os.WriteFile(ReloginBackupPath(dir), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if did, err := RecoverRelogin(acc); err != nil || did != "dropped" {
		t.Fatalf("did=%q err=%v", did, err)
	}
	if tok, _ := ReadToken(dir); tok != "new" {
		t.Fatal("the new login must stay")
	}
	if did, _ := RecoverRelogin(acc); did != "" {
		t.Fatal("nothing to do without a backup")
	}
}

func TestLoginHeldBy(t *testing.T) {
	isolatedManager(t)
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	writeCreds(t, a, "ua", "tok-a")
	writeCreds(t, b, "ub", "tok-b")
	writeCreds(t, c, "uc", "tok-a") // an old folder holding a's token
	accs := []Account{{UserID: "ua", ConfigDir: a}, {UserID: "ub", ConfigDir: b}}
	if got := LoginHeldBy(accs, c, "uc"); got != 0 {
		t.Fatalf("c holds a's token, got %d", got)
	}
	if got := LoginHeldBy(accs, b, "ub"); got != -1 {
		t.Fatalf("b's own entry is not a clash, got %d", got)
	}
	if got := LoginHeldBy(accs, c, "ua"); got != -1 {
		t.Fatalf("the same user re-registering is an update, not a clash, got %d", got)
	}
}
