package capture

import "syscall"

// DropRights takes this thread's ambient capabilities away, so that programs it
// starts get none.
func DropRights() error {
	const prCapAmbient, clearAll = 47, 4
	if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prCapAmbient, clearAll, 0, 0, 0, 0); e != 0 {
		return e
	}
	return nil
}
