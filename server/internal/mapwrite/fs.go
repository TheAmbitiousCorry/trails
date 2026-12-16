// Package mapwrite writes a checkout's map files under .trail/: entries, confirmation lines, map.md, and the moves and prunes the CLI makes. Every change goes through one lock per checkout, held across processes, and lands whole or not at all: a file is written beside its place and renamed over it, a change of several files is written to .trail/.journal first and finished from it after a crash. It never writes outside .trail/, never through a link, never over a file whose bytes are not what the caller read, and never runs git to stage, commit or switch anything.
package mapwrite

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// Hash is what a base names: "sha256:" and the hex sha256 of the bytes, doc.Doc.Hash for a document as read. An absent file has the hash "".
func Hash(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// crash is called between the steps of every change; a test sets it to kill the process at one of them. It is nil otherwise.
var crash func(step string)

func step(name string) {
	if crash != nil {
		crash(name)
	}
}

// fsys reaches one checkout's .trail/ through an os.Root opened at the checkout, so no name can lead out of it, whatever links lie on the way.
type fsys struct {
	top  string
	sub  string // the one folder under top it writes in: .trail, or private for this machine's notes
	root *os.Root
}

// unsafe is the refusal for a path the writer will not touch.
func unsafe(rel, why string) *trail.Refusal {
	return &trail.Refusal{Rule: "unsafe_path", Fix: rel + " " + why + ": Trails writes only regular files it can reach under .trail/ without a link; put the file back as a plain file or folder, then write again"}
}

// stale is the refusal for a file that is not what the caller read.
func stale(rel string) *trail.Refusal {
	return &trail.Refusal{Rule: "stale_edit", Fix: rel + " changed after you read it (someone edited it, by hand or through Trails): read it again and make your change on the newer text, passing the base that read returns"}
}

func openFS(top, sub string) (*fsys, error) {
	root, err := os.OpenRoot(top)
	if err != nil {
		return nil, err
	}
	f := &fsys{top: top, sub: sub, root: root}
	fi, err := root.Lstat(sub)
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("%s has no %s folder: %w", top, sub, err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		root.Close()
		return nil, unsafe(sub, "is a link or not a folder")
	}
	return f, nil
}

func (f *fsys) close() { f.root.Close() }

// checkRel refuses a name that is not a clean path under the folder.
func (f *fsys) checkRel(rel string) error {
	if !filepath.IsLocal(rel) || path.Clean(rel) != rel || !strings.HasPrefix(rel, f.sub+"/") || strings.Contains(rel, "\\") {
		return unsafe(rel, "is not a path inside "+f.sub+"/")
	}
	return nil
}

// walk checks every folder on the way to rel: each must be a real folder, never a link. It reports whether the last folder exists.
func (f *fsys) walk(rel string) (bool, error) {
	if err := f.checkRel(rel); err != nil {
		return false, err
	}
	parts := strings.Split(path.Dir(rel), "/")
	for i := range parts {
		dir := strings.Join(parts[:i+1], "/")
		fi, err := f.root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
			return false, unsafe(dir, "is a link or not a folder")
		}
	}
	return true, nil
}

// read returns rel's bytes and hash, or exists false. A link, a pipe or a folder at rel is refused, so it is never read through or replaced.
func (f *fsys) read(rel string) (data []byte, hash string, exists bool, err error) {
	ok, err := f.walk(rel)
	if err != nil || !ok {
		return nil, "", false, err
	}
	fi, err := f.root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}
	if !fi.Mode().IsRegular() {
		return nil, "", false, unsafe(rel, "is a link, a folder or a special file, which Trails did not create")
	}
	b, err := f.root.ReadFile(rel)
	if err != nil {
		return nil, "", false, err
	}
	return b, Hash(b), true, nil
}

// mkdirs makes rel's folders, refusing a link on the way.
func (f *fsys) mkdirs(rel string) error {
	parts := strings.Split(path.Dir(rel), "/")
	for i := range parts {
		dir := strings.Join(parts[:i+1], "/")
		fi, err := f.root.Lstat(dir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := f.root.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			continue
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
			return unsafe(dir, "is a link or not a folder")
		}
	}
	return nil
}

func randHex() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// tmpName is the file a change is written to before it takes rel's place: dot-prefixed, so the index and the layout check skip it, and ignored by .trail/.gitignore.
func tmpName(rel string) string {
	return path.Join(path.Dir(rel), "."+path.Base(rel)+"."+randHex()+".tmp")
}

// isTmp reports a name tmpName makes.
func isTmp(name string) bool {
	if !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".tmp") {
		return false
	}
	rest := strings.TrimSuffix(name, ".tmp")
	i := strings.LastIndexByte(rest, '.')
	if i < 0 || len(rest)-i-1 != 16 {
		return false
	}
	_, err := hex.DecodeString(rest[i+1:])
	return err == nil
}

// put makes rel hold data, or removes it when data is nil, only while it is what base says: base "" means rel must not exist. The new bytes go to a temporary file beside rel, synced, then take rel's place in one rename (a new file by a hard link, which fails when something took the name meanwhile), so a reader or a crash sees the old file or the new one. The bytes are compared with base again just before the swap.
func (f *fsys) put(rel, base string, data []byte) error {
	_, cur, exists, err := f.read(rel)
	if err != nil {
		return err
	}
	if cur != base { // an absent file hashes to "", so base "" means it must not exist
		return stale(rel)
	}
	if data == nil {
		if !exists {
			return nil
		}
		step("remove:" + rel)
		if _, again, _, err := f.read(rel); err != nil || again != cur {
			if err != nil {
				return err
			}
			return stale(rel)
		}
		if err := f.root.Remove(rel); err != nil {
			return err
		}
		step("removed:" + rel)
		return f.syncDir(path.Dir(rel))
	}
	if err := f.mkdirs(rel); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if exists {
		if fi, err := f.root.Lstat(rel); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	tmp := tmpName(rel)
	h, err := f.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	step("tmp-open:" + rel)
	if _, err := h.Write(data); err != nil {
		h.Close()
		f.root.Remove(tmp)
		return err
	}
	if err := h.Sync(); err != nil {
		h.Close()
		f.root.Remove(tmp)
		return err
	}
	if err := h.Close(); err != nil {
		f.root.Remove(tmp)
		return err
	}
	step("tmp-written:" + rel)
	if _, again, ex2, err := f.read(rel); err != nil || ex2 != exists || again != cur {
		f.root.Remove(tmp)
		if err != nil {
			return err
		}
		return stale(rel)
	}
	if exists {
		if err := f.root.Rename(tmp, rel); err != nil {
			f.root.Remove(tmp)
			return err
		}
	} else {
		if err := f.root.Link(tmp, rel); err != nil {
			f.root.Remove(tmp)
			if errors.Is(err, fs.ErrExist) {
				return stale(rel)
			}
			return err
		}
		step("linked:" + rel)
		if err := f.root.Remove(tmp); err != nil {
			return err
		}
	}
	step("placed:" + rel)
	return f.syncDir(path.Dir(rel))
}

// syncDir makes a rename in dir survive a power cut; a kill of the process alone needs nothing.
func (f *fsys) syncDir(dir string) error {
	d, err := f.root.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	d.Sync()
	return nil
}

// sweepTmp removes temporary files a killed change left in the folder: only names tmpName makes, only regular files.
func (f *fsys) sweepTmp() (int, error) {
	n := 0
	err := fs.WalkDir(f.root.FS(), f.sub, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.Type()&fs.ModeSymlink != 0 {
			return nil // never followed
		}
		if e.Type().IsRegular() && isTmp(e.Name()) && f.root.Remove(p) == nil {
			n++
		}
		return nil
	})
	return n, err
}
