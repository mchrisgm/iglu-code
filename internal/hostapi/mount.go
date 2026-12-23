package hostapi

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	// Host names and share or export paths, with no commas (the option
	// separator), control characters or dot-dot segments. SMB paths may
	// hold spaces, as Windows shares often do: mount takes the remote as
	// its own argument, never inside -o.
	smbRemote = regexp.MustCompile(`^//[A-Za-z0-9.-]+/[A-Za-z0-9._$/-][A-Za-z0-9._$/ -]*$`)
	nfsRemote = regexp.MustCompile(`^[A-Za-z0-9.-]+:/[A-Za-z0-9._/-]*$`)
	// SMB 3 only; vers=3 means 3.0 or newer.
	smbVersions = []string{"3", "3.0", "3.02", "3.1.1"}
)

// MountArgs checks a mount request and builds mount's arguments, with its
// credential in creds and the files belonging to the user id.
func MountArgs(m MountRequest, path, creds, id string) ([]string, error) {
	if strings.Contains(m.Remote, "/../") || strings.HasSuffix(m.Remote, "/..") {
		return nil, errors.New("the remote cannot hold a .. segment")
	}
	access := m.Mode
	switch m.Type {
	case "smb":
		switch {
		case !smbRemote.MatchString(m.Remote):
			return nil, errors.New("an smb remote is //server/share[/subpath]")
		case !ValidCredentialID(m.Credential):
			return nil, errors.New("an smb mount needs a credential put with put_credential")
		case !slices.Contains(smbVersions, m.SMBVersion):
			return nil, errors.New("the smb version must be 3, 3.0, 3.02 or 3.1.1")
		case m.NFSVersion != "" || m.Sec != "":
			return nil, errors.New("an smb mount takes no nfs version or sec")
		}
		file, dir := "0640", "0750"
		if m.Mode == "rw" {
			file, dir = "0660", "0770"
		}
		opts := []string{"vers=" + m.SMBVersion}
		if m.Seal {
			opts = append(opts, "seal") // sealing signs as well
		} else {
			opts = append(opts, "sign") // spec §8.1: signing is required
		}
		if m.NoDFS {
			opts = append(opts, "nodfs")
		}
		opts = append(opts, access, "credentials="+filepath.Join(creds, m.Credential),
			"uid="+id, "gid="+id, "file_mode="+file, "dir_mode="+dir, "nosuid", "nodev", "noexec")
		return []string{"-t", "cifs", "-o", strings.Join(opts, ","), m.Remote, path}, nil
	case "nfs":
		switch {
		case !nfsRemote.MatchString(m.Remote):
			return nil, errors.New("an nfs remote is server:/export[/subpath]")
		case m.Credential != "" || m.SMBVersion != "" || m.Seal || m.NoDFS:
			return nil, errors.New("an nfs mount takes no credential, smb version, seal or dfs")
		case m.NFSVersion != "" && m.NFSVersion != "4.1" && m.NFSVersion != "4.2":
			return nil, errors.New("the nfs version must be 4.1 or 4.2")
		case m.Sec != "" && m.Sec != "sys" && m.Sec != "krb5":
			return nil, errors.New("sec must be sys or krb5")
		}
		var opts []string
		if m.NFSVersion != "" {
			opts = append(opts, "vers="+m.NFSVersion)
		}
		if m.Sec != "" {
			opts = append(opts, "sec="+m.Sec)
		}
		opts = append(opts, access, "nosuid", "nodev", "noexec")
		return []string{"-t", "nfs", "-o", strings.Join(opts, ","), m.Remote, path}, nil
	}
	return nil, errors.New("the type must be smb or nfs")
}

// CredentialFile is an SMB credentials file; a value holding a line break
// would add lines of its own, so it is refused.
func CredentialFile(user, password, domain string) (string, error) {
	if strings.ContainsAny(user+password+domain, "\r\n\x00") {
		return "", errors.New("the sign-in holds a line break, which a credentials file cannot")
	}
	f := "username=" + user + "\npassword=" + password + "\n"
	if domain != "" {
		f += "domain=" + domain + "\n"
	}
	return f, nil
}
