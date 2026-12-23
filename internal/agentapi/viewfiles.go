package agentapi

import (
	"cmp"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// The read-only file viewer (spec §15.2), used by the agent on a running
// igloo and by iglu-hostd on a stopped one. root keeps every path inside it.

// ViewDir lists one folder, symbolic links listed and not followed.
func ViewDir(root *os.Root, rel string) (Listing, error) {
	out := Listing{Path: rel, Entries: []FileEntry{}}
	dir, err := root.Open(rel)
	if err != nil {
		return out, refusedFile(err)
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(MaxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return out, refusedFile(err)
	}
	if len(entries) > MaxEntries {
		entries, out.Truncated = entries[:MaxEntries], true
	}
	for _, e := range entries {
		f := FileEntry{Name: e.Name(), Kind: "other"}
		switch t := e.Type(); {
		case t.IsDir():
			f.Kind = "dir"
		case t&fs.ModeSymlink != 0:
			f.Kind = "link"
		case t.IsRegular():
			f.Kind = "file"
		}
		if info, err := e.Info(); err == nil {
			f.Size, f.Modified = info.Size(), info.ModTime().UTC()
		}
		out.Entries = append(out.Entries, f)
	}
	slices.SortFunc(out.Entries, func(a, b FileEntry) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

// ViewFile reads the first most bytes of a regular file, as text when it is
// UTF-8 without NUL bytes, otherwise only that it is binary.
func ViewFile(root *os.Root, rel string, most int64) (FileContent, error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return FileContent{}, refusedFile(err)
	}
	if !info.Mode().IsRegular() {
		return FileContent{}, &Refused{Status: http.StatusBadRequest, Message: "only regular files can be read"}
	}
	f, err := root.Open(rel)
	if err != nil {
		return FileContent{}, refusedFile(err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, most))
	if err != nil {
		return FileContent{}, refusedFile(err)
	}
	out := FileContent{Path: rel, Size: info.Size(), Modified: info.ModTime().UTC(), Truncated: info.Size() > int64(len(data))}
	if out.Truncated { // a cut may split a character
		for i := 1; i < utf8.UTFMax && len(data) > 0 && !utf8.Valid(data); i++ {
			data = data[:len(data)-1]
		}
	}
	if utf8.Valid(data) && !slices.Contains(data, 0) {
		out.Text = string(data)
	} else {
		out.Binary = true
	}
	return out, nil
}

func refusedFile(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &Refused{Status: http.StatusNotFound, Message: "there is no such file or folder"}
	case errors.Is(err, fs.ErrPermission):
		return &Refused{Status: http.StatusForbidden, Message: "it may not be read"}
	default:
		// os.Root's escape refusal and "not a directory" land here.
		return &Refused{Status: http.StatusBadRequest, Message: "that path cannot be read"}
	}
}

// DriveFolder names the attached drives in the viewer's and the Downloads
// panel's paths: @drives/<slug>/... is under /mnt/drives in the igloo. Iglu
// asks for it only where data.download_from_drives allows (spec §8.5).
const DriveFolder = "@drives"

// DrivePath splits a path the way the agent reads it: rel is what follows
// @drives, and ok says the path is on a drive.
func DrivePath(p string) (rel string, ok bool) {
	p = path.Clean("/" + p)[1:]
	if p == DriveFolder {
		return ".", true
	}
	return strings.CutPrefix(p, DriveFolder+"/")
}
