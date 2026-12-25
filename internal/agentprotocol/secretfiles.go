package agentprotocol

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// SecretFilesTask delivers rendered configuration files into memory-backed
// storage of a server (docs/CONFIG-FILES.md). Its actions are "status",
// "sync" and "remove". The body carries values: it is never logged, and the
// answer has names and digests only.
const SecretFilesTask = "secret-files"

const (
	// MaxSecretFile and MaxSecretFiles limit one file and one assignment.
	MaxSecretFile  = 128 << 10
	MaxSecretFiles = 512 << 10
	MaxSecretCount = 100
	// SecretFilesMeta is the agent's own record in an assignment's folder.
	SecretFilesMeta = ".wmi-files.json"
)

// SecretFile is one file. Path is relative to the assignment's folder.
type SecretFile struct {
	Path    string
	Mode    uint32
	UID     int
	GID     int
	Content []byte
}

// SecretFiles is the body of a task. Name is the assignment's folder below
// the directory the agent was started with; the agent writes nowhere else.
type SecretFiles struct {
	Name  string       `json:",omitempty"`
	Files []SecretFile `json:",omitempty"`
	// KeepHours: without a word from Core for that long, the agent removes
	// the files. 0 keeps them until the server restarts.
	KeepHours int
	// DropOnStop: the agent removes the files when it is stopped.
	DropOnStop bool `json:",omitempty"`
	// Drop are, by folder, the files that are sensitive and go when the
	// agent is stopped, where not every file does.
	Drop map[string][]string `json:",omitempty"`
	// Ends are, by folder, when an assignment ends. The agent keeps to it
	// without Core as well.
	Ends map[string]time.Time `json:",omitempty"`
}

// SecretFilesState is the answer: what every folder holds now.
type SecretFilesState struct {
	Dir string
	// Swap: the server can move memory to disk.
	Swap    bool
	Folders []SecretFolder
}

// SecretFolder is an assignment's folder, with the digest of what is in it.
type SecretFolder struct {
	Name, Digest string
}

var (
	secretFolder  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	secretSegment = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.@+-]{0,99}$`)
)

// SecretFolderName says whether a folder's name is allowed.
func SecretFolderName(s string) bool { return secretFolder.MatchString(s) }

// CheckSecretPath refuses every path that is not a plain relative one.
func CheckSecretPath(p string) error {
	bad := errors.New("A path has 1 to 8 parts of letters, digits and . _ - @ +, separated by /, and stays in its folder")
	parts := strings.Split(p, "/")
	if len(p) > 300 || len(parts) > 8 || path.Clean(p) != p {
		return bad
	}
	for _, s := range parts {
		if !secretSegment.MatchString(s) || s == "." || s == ".." || strings.HasPrefix(s, ".wmi") {
			return bad
		}
	}
	return nil
}

// Check is what Core and the agent both hold a delivery to.
func (s SecretFiles) Check() error {
	if !SecretFolderName(s.Name) {
		return errors.New("Invalid folder")
	}
	if len(s.Files) == 0 || len(s.Files) > MaxSecretCount {
		return errors.New("An assignment has 1 to 100 files")
	}
	seen, size := []string{}, 0
	for _, f := range s.Files {
		if err := CheckSecretPath(f.Path); err != nil {
			return err
		}
		// Neither a repeated file nor a file where another needs a folder.
		for _, other := range seen {
			if other == f.Path || strings.HasPrefix(other, f.Path+"/") || strings.HasPrefix(f.Path, other+"/") {
				return errors.New("Two files need the same path: " + f.Path)
			}
		}
		seen = append(seen, f.Path)
		if f.Mode&^0o770 != 0 || f.Mode&0o400 == 0 {
			return errors.New("A file's mode is between 0400 and 0770")
		}
		if f.UID < 0 || f.GID < 0 || f.UID > 1<<31-2 || f.GID > 1<<31-2 {
			return errors.New("Invalid file owner")
		}
		if len(f.Content) > MaxSecretFile {
			return errors.New("A file is larger than 128 KB: " + f.Path)
		}
		size += len(f.Content)
	}
	if size > MaxSecretFiles {
		return errors.New("The files are larger than 512 KB together")
	}
	return nil
}

// Digest identifies the files, their owners and modes. It is made from
// values without a key, so it is only compared, never stored or shown.
func Digest(files []SecretFile) string {
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b SecretFile) int { return strings.Compare(a.Path, b.Path) })
	h := sha256.New()
	number := func(n uint64) {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], n)
		h.Write(b[:])
	}
	for _, f := range files {
		number(uint64(len(f.Path)))
		h.Write([]byte(f.Path))
		number(uint64(f.Mode))
		number(uint64(f.UID))
		number(uint64(f.GID))
		number(uint64(len(f.Content)))
		h.Write(f.Content)
	}
	return hex.EncodeToString(h.Sum(nil))
}
