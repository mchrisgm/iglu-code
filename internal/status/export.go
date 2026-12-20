package status

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Export writes the static copy of the page into dir (spec §19.6):
// status.html, status.json and feed.atom, each replaced whole so a reader
// never sees half a file. Nothing else in dir is touched.
func Export(dir string, s Status, base string) error {
	info, err := os.Stat(dir)
	switch {
	case err != nil:
		return fmt.Errorf("status: export folder: %w", err)
	case !info.IsDir():
		return errors.New("status: the export path is not a folder")
	}
	var page, feed bytes.Buffer
	if err := RenderStatic(&page, s); err != nil {
		return err
	}
	if err := Feed(&feed, s, base); err != nil {
		return err
	}
	doc, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	for name, body := range map[string][]byte{"status.html": page.Bytes(), "status.json": doc, "feed.atom": feed.Bytes()} {
		if err := replace(filepath.Join(dir, name), body); err != nil {
			return err
		}
	}
	return nil
}

// replace writes body to a new file beside path, then renames it over path.
func replace(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".status-*")
	if err != nil {
		return fmt.Errorf("status: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone already after a rename
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("status: %w", err)
	}
	// A web server or share serves these to the LAN, as /status is.
	if err := tmp.Chmod(0o644); err != nil { //nolint:gosec // G302: public by design
		_ = tmp.Close()
		return fmt.Errorf("status: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	return nil
}

// ReadExport reads the status.json of a static copy back, for iglu-admin.
func ReadExport(dir string) (Status, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "status.json")) //nolint:gosec // G304: the admin's own export folder
	if err != nil {
		return Status{}, fmt.Errorf("status: %w", err)
	}
	var s Status
	if err := json.Unmarshal(raw, &s); err != nil {
		return Status{}, fmt.Errorf("status: status.json: %w", err)
	}
	return s, nil
}
