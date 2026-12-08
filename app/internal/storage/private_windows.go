//go:build windows

package storage

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// protection reads what the volume of dir keeps (keepsACLs) and, where it
// keeps ACLs, whether this user may set the owner and the DACL of dir, which
// makePrivate does: opening it for both asks Windows that without changing
// anything. A folder somebody else owns and has not given this user full
// control of is refused here, before the application is stopped for the move.
func protection(dir string) (Protection, error) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	root := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(path, &root[0], uint32(len(root))); err != nil {
		return 0, fmt.Errorf("无法识别新目录所在的磁盘：%w", err)
	}
	driveType := windows.GetDriveType(&root[0])
	var flags uint32
	if driveType != windows.DRIVE_REMOTE {
		// A share's answer is not needed: it is another machine's either way.
		if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, &flags, nil, 0); err != nil {
			return 0, fmt.Errorf("无法读取新目录所在磁盘的信息：%w", err)
		}
	}
	if !keepsACLs(flags, driveType) {
		return Unprotectable, nil
	}
	h, err := windows.CreateFile(path, windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, fmt.Errorf("没有权限更改这个文件夹的访问权限（它可能是其他账户建立的），请在自己的文件夹里新建一个空文件夹再选：%w", err)
	}
	windows.CloseHandle(h)
	return Protectable, nil
}

// makePrivate makes the current user the owner of dir and gives it a
// protected DACL that lets in only the system, the administrators and the
// current user, as the profile folder Klip leaves does: the settings hold the
// login's tokens, and an empty folder picked on a share or a public drive
// would otherwise pass its own ACL on to them (the 0600 mode of the files
// means nothing to Windows). What is created inside inherits it.
//
// The owner matters as much as the DACL: whoever owns the folder may rewrite
// its DACL at any time. Taking ownership needs the right to (full control
// gives it); a folder whose owner stays somebody else is refused.
func makePrivate(dir string) error {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	me := u.User.Sid
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;%s)", me.String()))
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		me, nil, dacl, nil); err != nil {
		return err
	}
	// Read back what Windows has now, not what was asked for.
	got, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := got.Owner()
	if err != nil {
		return err
	}
	if owner == nil || !owner.Equals(me) {
		return errors.New("目录的所有者不是当前用户")
	}
	control, _, err := got.Control()
	if err != nil {
		return err
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("目录仍继承上级的访问权限")
	}
	return nil
}
