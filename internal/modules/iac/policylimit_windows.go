//go:build windows

package iac

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows the evaluation process puts itself in a job object that limits
// its memory and allows it no child process. Windows offers no limit on
// opening files: there the allowed builtins alone keep a policy from
// reaching files or the network.

func limitsAvailable() bool { return true }

func limitProcess(memory int64) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS |
		windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION
	info.BasicLimitInformation.ActiveProcessLimit = 1
	info.ProcessMemoryLimit = uintptr(memory)
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return err
	}
	// The job's handle stays open for the process's life.
	return windows.AssignProcessToJobObject(job, windows.CurrentProcess())
}

func closeProcess() error { return nil }
