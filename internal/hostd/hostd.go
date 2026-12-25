// Package hostd is iglu-hostd, the helper on each Proxmox node (spec §8.5).
// Unprivileged igloos cannot mount network drives, so the node does it for
// them. It serves a fixed set of validated actions to Iglu alone, over
// mutual TLS, never runs a command Iglu names, and logs every action.
package hostd

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

// Server answers Iglu's calls.
type Server struct {
	// Creds is the tmpfs folder credential files go in
	// (/run/iglu-hostd/creds).
	Creds string
	// MountInfo is read for list_mounts (/proc/self/mountinfo).
	MountInfo string
	// Root stands in for hostapi.DrivesRoot in tests; empty outside them.
	Root string
	// PVE stands in for /etc/pve in tests; empty outside them.
	PVE string
	// FS stands in for / before /sys, /proc and /dev in tests of graphics
	// cards; empty outside them.
	FS string
	// Run runs mount and umount (exec outside tests).
	Run func(ctx context.Context, name string, args ...string) error
	// Output runs pct config and returns what it printed (Output outside tests).
	Output func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Look finds a scanner by name (Look outside tests).
	Look func(name string) (string, error)
	// Probe checks a mounted drive still answers (Statfs outside tests); nil
	// reports none stale.
	Probe func(path string) (free uint64, err error)

	// Update replaces iglu-hostd with a newer one (spec §15.4), which must
	// answer at Addr; Leave then ends this one, and systemd starts the new one.
	Update release.Program
	Addr   string
	Leave  func()

	probes Probes

	mu sync.Mutex
	// scanning is held while a template is scanned.
	scanning sync.Mutex
}

// Handler returns the fixed actions. Anything else is 404.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /list_mounts", s.listMounts)
	mux.HandleFunc("POST /put_credential", s.putCredential)
	mux.HandleFunc("POST /drop_credential", s.dropCredential)
	mux.HandleFunc("POST /mount_source", s.mountSource)
	mux.HandleFunc("POST /unmount_source", s.unmountSource)
	mux.HandleFunc("POST /conntrack_flush", s.conntrackFlush)
	mux.HandleFunc("POST /bind_drives", s.bindDrives)
	mux.HandleFunc("POST /set_docker", s.setDocker)
	mux.HandleFunc("POST /suspend_mount", s.suspendMount)
	mux.HandleFunc("POST /resume_mount", s.resumeMount)
	mux.HandleFunc("POST /flow_counts", s.flowCounts)
	mux.HandleFunc("POST /save_point_sizes", s.savePointSizes)
	mux.HandleFunc("POST /adopt_guest", s.adoptGuest)
	mux.HandleFunc("POST /view_files", s.viewFiles)
	mux.HandleFunc("POST /set_services", s.setServices)
	mux.HandleFunc("POST /storage_encryption_check", s.storageEncryptionCheck)
	mux.HandleFunc("POST /gpus", s.readGPUs)
	mux.HandleFunc("POST /set_mig", s.setMIG)
	mux.HandleFunc("POST /set_gpus", s.setGPUs)
	mux.HandleFunc("POST /version", s.version)
	mux.HandleFunc("POST /update", s.update)
	mux.HandleFunc("POST /scan_template", s.scanTemplate)
	return mux
}

// decode reads a small JSON body, refusing fields the action does not take.
func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	return decodeUpTo(w, r, 2*hostapi.MaxCredential, into)
}

func decodeUpTo(w http.ResponseWriter, r *http.Request, most int64, into any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, most))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		refuse(w, r, http.StatusBadRequest, "the request cannot be read: "+err.Error())
		return false
	}
	return true
}

func refuse(w http.ResponseWriter, r *http.Request, status int, msg string) {
	slog.Warn("an action was refused", "action", strings.TrimPrefix(r.URL.Path, "/"), "from", r.RemoteAddr, "reason", msg)
	http.Error(w, msg, status)
}

func done(r *http.Request, attrs ...any) {
	slog.Info("action done", append([]any{"action", strings.TrimPrefix(r.URL.Path, "/"), "from", r.RemoteAddr}, attrs...)...)
}

func (s *Server) listMounts(w http.ResponseWriter, r *http.Request) {
	if !decode(w, r, &struct{}{}) {
		return
	}
	mounts, err := ReadMounts(s.MountInfo, hostapi.DrivesRoot)
	if err != nil {
		slog.Error("the mount table cannot be read", "error", err.Error())
		http.Error(w, "the mount table cannot be read", http.StatusInternalServerError)
		return
	}
	if s.Probe != nil {
		s.probes.Stale(s.Probe, mounts, ProbeTimeout)
	}
	done(r, "mounts", len(mounts))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hostapi.Mounts{Mounts: mounts})
}

func (s *Server) putCredential(w http.ResponseWriter, r *http.Request) {
	var c hostapi.Credential
	if !decode(w, r, &c) {
		return
	}
	switch {
	case !hostapi.ValidCredentialID(c.ID):
		refuse(w, r, http.StatusBadRequest, "the credential id must be lower-case letters, digits and hyphens")
		return
	case c.Content == "" || len(c.Content) > hostapi.MaxCredential:
		refuse(w, r, http.StatusBadRequest, fmt.Sprintf("a credential must hold 1 to %d bytes", hostapi.MaxCredential))
		return
	}
	if err := os.MkdirAll(s.Creds, 0o700); err != nil {
		slog.Error("the credentials folder cannot be made", "error", err.Error())
		http.Error(w, "the credential cannot be stored", http.StatusInternalServerError)
		return
	}
	if err := write(filepath.Join(s.Creds, c.ID), []byte(c.Content)); err != nil {
		slog.Error("a credential cannot be stored", "id", c.ID, "error", err.Error())
		http.Error(w, "the credential cannot be stored", http.StatusInternalServerError)
		return
	}
	done(r, "id", c.ID) // never the content
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) dropCredential(w http.ResponseWriter, r *http.Request) {
	var c hostapi.CredentialRef
	if !decode(w, r, &c) {
		return
	}
	if !hostapi.ValidCredentialID(c.ID) {
		refuse(w, r, http.StatusBadRequest, "the credential id must be lower-case letters, digits and hyphens")
		return
	}
	if err := os.Remove(filepath.Join(s.Creds, c.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Error("a credential cannot be dropped", "id", c.ID, "error", err.Error())
		http.Error(w, "the credential cannot be dropped", http.StatusInternalServerError)
		return
	}
	done(r, "id", c.ID)
	w.WriteHeader(http.StatusNoContent)
}

// write replaces a file whole, readable by root alone, so a mount never reads
// half a credential.
func write(name string, data []byte) error {
	tmp := name + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // name is under Creds with a validated id
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, name)
}

// ReadMounts lists the mounts below root from a mountinfo file
// (proc(5)): mount point is field 5, then after the "-" separator come the
// file system type and the source.
func ReadMounts(file, root string) ([]hostapi.Mount, error) {
	f, err := os.Open(file) //nolint:gosec // /proc/self/mountinfo outside tests
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	mounts := []hostapi.Mount{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		sep := -1
		for i, v := range fields {
			if v == "-" && i >= 6 {
				sep = i
				break
			}
		}
		if sep < 0 || len(fields) < sep+3 {
			continue
		}
		path := unescape(fields[4])
		if !strings.HasPrefix(path, root+"/") {
			continue
		}
		ro := false
		for _, o := range strings.Split(fields[5], ",") {
			ro = ro || o == "ro"
		}
		mounts = append(mounts, hostapi.Mount{Path: path, FSType: fields[sep+1], Source: unescape(fields[sep+2]), ReadOnly: ro})
	}
	return mounts, sc.Err()
}

// unescape undoes mountinfo's octal escapes (\040 for a space and so on).
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, ok := octal(s[i+1 : i+4]); ok {
				b.WriteByte(v)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func octal(s string) (byte, bool) {
	var v byte
	for i, c := range []byte(s) {
		if c < '0' || c > '7' || (i == 0 && c > '3') { // \377 is the largest byte
			return 0, false
		}
		v = v*8 + c - '0'
	}
	return v, true
}

// TLSConfig loads the node's certificate and the CA that signed Iglu's
// client certificate: a caller without a certificate from that CA, made for
// client use, is refused in the handshake.
func TLSConfig(caFile, certFile, keyFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("the node's certificate cannot be loaded: %w", err)
	}
	pem, err := os.ReadFile(caFile) //nolint:gosec // a path from the unit file
	if err != nil {
		return nil, fmt.Errorf("the CA cannot be read: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("the CA file holds no certificate")
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool,
	}, nil
}
