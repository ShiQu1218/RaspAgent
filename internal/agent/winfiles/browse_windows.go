package winfiles

import (
	"os"

	"golang.org/x/sys/windows"
)

func skipBrowseFolder(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, errInvalidBrowsePath
	}
	attributes, err := windows.GetFileAttributes(name)
	if err != nil {
		return false, err
	}
	return attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || attributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) == windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM, nil
}

func browseDrives() ([]browseFolder, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	folders := []browseFolder{}
	for drive := byte('A'); drive <= 'Z'; drive++ {
		if mask&(1<<(drive-'A')) == 0 {
			continue
		}
		path := string(drive) + `:\`
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			folders = append(folders, browseFolder{Name: path, Path: path})
		}
	}
	return folders, nil
}
