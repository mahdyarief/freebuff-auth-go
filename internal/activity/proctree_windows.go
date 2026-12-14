//go:build windows

package activity

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func loadTreeOS() (ProcTree, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil, err
	}
	tree := ProcTree{}
	for {
		tree = addChild(tree, int(entry.ParentProcessID), int(entry.ProcessID))
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return tree, nil
}
