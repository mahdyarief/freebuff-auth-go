package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ExportResult says what an export wrote.
type ExportResult struct {
	Dir   string `json:"dir"`
	Chats int    `json:"chats"` // chat folders copied (with --chats)
}

// ExportProfile writes acc as a plain Freebuff profile folder that `import`
// (or Freebuff itself, via FREEBUFF_CONFIG_DIR) can use on any computer.
//
// The token goes into credentials.json: an OS credential item cannot move to
// another machine. Device-bound files (device-key.json, analytics-id.json)
// stay behind. With chats, the projects/ tree (chats) and the prompt history
// are copied too, following shared-history links to their content.
func ExportProfile(acc Account, dst string, chats bool) (ExportResult, error) {
	res := ExportResult{Dir: dst}
	if err := verifyProfile(acc); err != nil {
		return res, err
	}
	token, ok := ReadToken(acc.ConfigDir)
	if !ok {
		return res, fmt.Errorf("account %s has no login token to export; log it in again first (freebuff-auth relogin)", Sanitize(acc.Email))
	}
	if entries, err := os.ReadDir(dst); err == nil && len(entries) > 0 {
		return res, fmt.Errorf("%s is not empty; export into a new or empty folder", dst)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return res, err
	}
	if err := privateDir(dst); err != nil {
		return res, err
	}

	data, err := os.ReadFile(filepath.Join(acc.ConfigDir, "credentials.json"))
	if err != nil {
		return res, err
	}
	creds, err := fileProfileWithToken(data, token)
	if err != nil {
		return res, fmt.Errorf("preparing credentials.json: %w", err)
	}
	if err := writeSecureFile(filepath.Join(dst, "credentials.json"), creds); err != nil {
		return res, err
	}
	if err := copyIfExists(filepath.Join(acc.ConfigDir, "settings.json"), filepath.Join(dst, "settings.json")); err != nil {
		return res, err
	}
	if !chats {
		return res, nil
	}
	if err := copyIfExists(filepath.Join(acc.ConfigDir, "message-history.json"), filepath.Join(dst, "message-history.json")); err != nil {
		return res, err
	}
	n, err := copyTree(filepath.Join(acc.ConfigDir, "projects"), filepath.Join(dst, "projects"), 0)
	res.Chats = n
	return res, err
}

// fileProfileWithToken returns credentials.json content with the token in
// the file and no keychain pointer.
func fileProfileWithToken(data []byte, token string) ([]byte, error) {
	out, err := withAuthToken(data, token)
	if err != nil {
		return nil, err
	}
	var val map[string]map[string]json.RawMessage
	if err := json.Unmarshal(out, &val); err != nil {
		return nil, err
	}
	delete(val["default"], "tokenStore")
	return json.MarshalIndent(val, "", "  ")
}

// copyTree copies src into dst, following links (shared-history junctions)
// to their content, and counts the chat folders (parents named "chats").
func copyTree(src, dst string, depth int) (int, error) {
	if depth > 16 {
		return 0, fmt.Errorf("%s: folders nested too deep (a link loop?)", src)
	}
	info, err := os.Stat(src) // follows links
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		data, err := os.ReadFile(src)
		if err != nil {
			return 0, err
		}
		return 0, writeSecureFile(dst, data)
	}
	if err := privateDir(dst); err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, e := range entries {
		n, err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), depth+1)
		if err != nil {
			return count, err
		}
		count += n
		if filepath.Base(src) == "chats" {
			if st, err := os.Stat(filepath.Join(src, e.Name())); err == nil && st.IsDir() {
				count++
			}
		}
	}
	return count, nil
}
