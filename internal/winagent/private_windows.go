package winagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The agent's folder holds its identity: whoever reads it can be this
// server to Core, and whoever writes it decides who the agent obeys. Go's
// file modes do nothing for that on Windows, so the access list is set and
// checked here: SYSTEM and Administrators, inherited from nowhere.
const privateSDDL = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// Anyone may create folders in ProgramData, and who owns one may always
// change its access list. So a folder somebody else made is not used.
func trustedSID(sid *windows.SID) bool {
	if sid == nil {
		return false
	}
	if sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return true
	}
	// The user the agent or its installer runs as, such as an administrator
	// whose own account owns what they create.
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && sid.Equals(user.User.Sid)
}

// link reports a junction or symbolic link, which could lead elsewhere.
func link(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0
}

// CheckPrivate says why a file or folder of the agent is not private, or
// nil: a link, an owner or an access entry other than SYSTEM,
// Administrators and the agent's own user.
func CheckPrivate(path string) error {
	if link(path) {
		return fmt.Errorf("%s is a link", path)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("the access list of %s cannot be read: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || !trustedSID(owner) {
		return fmt.Errorf("%s belongs to another user (%s)", path, owner)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		// No list at all lets everybody in.
		return fmt.Errorf("%s has no access list", path)
	}
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			if sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)); !trustedSID(sid) {
				return fmt.Errorf("%s can be opened by another user (%s)", path, sid)
			}
		default:
			return fmt.Errorf("%s has an access entry the agent does not know", path)
		}
	}
	return nil
}

// MakePrivate gives a file or folder the private access list. With an
// elevated caller it also belongs to Administrators afterwards.
func MakePrivate(path string) error {
	if link(path) {
		return fmt.Errorf("%s is a link", path)
	}
	sd, err := windows.SecurityDescriptorFromString(privateSDDL)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// PrivateFolder makes dir when it is missing and keeps it private. One that
// another user made is refused: they could have put files in it.
func PrivateFolder(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		sd, err := windows.SecurityDescriptorFromString(privateSDDL)
		if err != nil {
			return err
		}
		name, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return err
		}
		// Private from the start, so nobody can open it in between. It fails
		// when somebody else just made it.
		sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
		sa.Length = uint32(unsafe.Sizeof(*sa))
		if err := windows.CreateDirectory(name, sa); err != nil {
			return fmt.Errorf("%s cannot be made: %w", dir, err)
		}
		return CheckPrivate(dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || link(dir) {
		return fmt.Errorf("%s is not a folder", dir)
	}
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	if owner, _, err := sd.Owner(); err != nil || !trustedSID(owner) {
		return fmt.Errorf("%s was made by another user (%s). Look at what is in it, remove it and try again", dir, owner)
	}
	if CheckPrivate(dir) == nil {
		return nil
	}
	if err := MakePrivate(dir); err != nil {
		return err
	}
	return CheckPrivate(dir)
}
