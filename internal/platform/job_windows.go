package platform

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job holds processes and everything they start, which end together: when
// the job is closed, and when this program ends in any way.
type Job struct {
	handle windows.Handle
	once   sync.Once
}

func NewJob() (*Job, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return &Job{handle: h}, nil
}

// Add puts a process into the job, by its handle.
func (j *Job) Add(process windows.Handle) error {
	return windows.AssignProcessToJobObject(j.handle, process)
}

// AddID puts a process into the job, by its ID.
func (j *Job) AddID(pid int) error {
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(p)
	return j.Add(p)
}

// Close ends what is still running in the job.
func (j *Job) Close() {
	j.once.Do(func() {
		_ = windows.TerminateJobObject(j.handle, 1)
		windows.CloseHandle(j.handle)
	})
}
