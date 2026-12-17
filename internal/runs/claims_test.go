package runs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStore_ClaimPreservesOwnershipAndSeparatesGatewaySessions(t *testing.T) {
	allAlive(t)
	home := t.TempDir()
	store := NewStoreAt(home)
	// A CLI run auto claim is later rewritten by Store.Start (runAccount)
	// without losing owner/session id.
	if err := store.Claim(RunRecord{
		AccountKey: "k1", PID: 101, Owner: OwnerCLI, SessionID: "cli-sess", State: StateWorking,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Start("k1", 101, "/cwd", "hash", "chat-1"); err != nil {
		t.Fatal(err)
	}
	rec, ok := store.readFile(filepath.Join(home, "run", "101.json"))
	if !ok {
		t.Fatal("CLI claim file missing")
	}
	if rec.Owner != OwnerCLI || rec.SessionID != "cli-sess" || rec.ChatID != "chat-1" {
		t.Fatalf("Start dropped ownership fields: %+v", rec)
	}

	// One gateway PID can own several session claims in separate files.
	store2 := NewStoreAt(t.TempDir())
	if err := store2.Claim(RunRecord{AccountKey: "k1", PID: 202, Owner: OwnerGateway, SessionID: "s-a", State: StateIdle}); err != nil {
		t.Fatal(err)
	}
	if err := store2.Claim(RunRecord{AccountKey: "k2", PID: 202, Owner: OwnerGateway, SessionID: "s-b", State: StateIdle}); err != nil {
		t.Fatal(err)
	}
	recs, err := store2.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("expected 2 gateway session claims for one PID, got %d: %+v", len(recs), recs)
	}
	if err := store2.Release(RunRecord{PID: 202, Owner: OwnerGateway, SessionID: "s-a"}); err != nil {
		t.Fatal(err)
	}
	recs, _ = store2.List()
	if len(recs) != 1 || recs[0].SessionID != "s-b" {
		t.Fatalf("released wrong gateway claim: %+v", recs)
	}
}

func TestStore_LegacyRecordIsExternallyOwned(t *testing.T) {
	var legacy RunRecord
	if !legacy.IsExternallyOwned() || legacy.IsGateway() {
		t.Fatal("legacy record must be treated as externally owned")
	}
	cli := RunRecord{Owner: OwnerCLI}
	if !cli.IsExternallyOwned() {
		t.Fatal("CLI record must not be treated as gateway owned")
	}
	gw := RunRecord{Owner: OwnerGateway}
	if gw.IsExternallyOwned() || !gw.IsGateway() {
		t.Fatal("gateway record owner mismatch")
	}
}

func TestStore_ReconcileReleasesDeadOnceAndQuarantinesCorrupt(t *testing.T) {
	home := t.TempDir()
	store := NewStoreAt(home)
	if err := store.Claim(RunRecord{AccountKey: "k1", PID: 999999, Owner: OwnerGateway, SessionID: "dead", State: StateIdle}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "run", "broken.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := store.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Released) != 1 || res.Released[0].SessionID != "dead" {
		t.Fatalf("dead claim not released once: %+v", res.Released)
	}
	if len(res.Quarantined) != 1 {
		t.Fatalf("corrupt claim not quarantined: %+v", res.Quarantined)
	}
	if _, err := os.Stat(filepath.Join(home, "run", "broken.json")); !os.IsNotExist(err) {
		t.Fatalf("corrupt claim should be moved aside: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "run", "broken.json.quarantine")); err != nil {
		t.Fatalf("quarantine file missing: %v", err)
	}
	// Reconcile again releases nothing more: release happened once.
	res2, err := store.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Released) != 0 {
		t.Fatalf("stale claim released twice: %+v", res2.Released)
	}
}

func TestNewSessionIDUnique(t *testing.T) {
	a, b := NewSessionID(), NewSessionID()
	if a == "" || b == "" || a == b {
		t.Fatalf("session ids not unique: %q %q", a, b)
	}
}

// An unreadable run dir (root replaced by a file) must fail closed: it could
// hide a claim, so HasUncertainClaims reports true instead of pretending the
// store is empty.
func TestStore_HasUncertainClaimsFailsClosedOnUnreadableRoot(t *testing.T) {
	home := t.TempDir()
	store := NewStoreAt(home)
	if store.HasUncertainClaims() {
		t.Fatal("missing run dir must not count as uncertain")
	}
	if err := os.WriteFile(filepath.Join(home, "run"), []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !store.HasUncertainClaims() {
		t.Fatal("unreadable run dir must fail closed")
	}
}
