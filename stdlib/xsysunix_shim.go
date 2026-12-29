package stdlib

import (
	"runtime"

	"github.com/cogentcore/mvm/goparser"
)

// x/sys/unix declares these bodyless (assembly jumping to the syscall package);
// reimplement them as pure-Go wrappers over the bridged syscall equivalents.
const xsysUnixSyscallShim = `package unix

import "syscall"

func Syscall(trap, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	return syscall.Syscall(trap, a1, a2, a3)
}

func Syscall6(trap, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	return syscall.Syscall6(trap, a1, a2, a3, a4, a5, a6)
}

func RawSyscall(trap, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	return syscall.RawSyscall(trap, a1, a2, a3)
}

func RawSyscall6(trap, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	return syscall.RawSyscall6(trap, a1, a2, a3, a4, a5, a6)
}

func SyscallNoError(trap, a1, a2, a3 uintptr) (r1, r2 uintptr) {
	r1, r2, _ = syscall.Syscall(trap, a1, a2, a3)
	return r1, r2
}

func RawSyscallNoError(trap, a1, a2, a3 uintptr) (r1, r2 uintptr) {
	r1, r2, _ = syscall.RawSyscall(trap, a1, a2, a3)
	return r1, r2
}
`

// On darwin, it calls the functions of libSystem through trampolines in assembly,
// of which the addresses are 0 here. This has, as system calls, the few that programs
// use to check whether they write to a terminal, and to allocate memory.
const xsysUnixDarwinShim = `package unix

import "syscall"

func init() {
	libc_ioctl_trampoline_addr = SYS_IOCTL
	libc_fcntl_trampoline_addr = SYS_FCNTL
	libc_sysctl_trampoline_addr = SYS_SYSCTL
	libc_mmap_trampoline_addr = SYS_MMAP
	libc_munmap_trampoline_addr = SYS_MUNMAP
	libc_mprotect_trampoline_addr = SYS_MPROTECT
	libc_madvise_trampoline_addr = SYS_MADVISE
}

func syscall_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	if fn == 0 {
		return 0, 0, ENOSYS
	}
	return syscall.Syscall(fn, a1, a2, a3)
}

func syscall_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	if fn == 0 {
		return 0, 0, ENOSYS
	}
	return syscall.Syscall6(fn, a1, a2, a3, a4, a5, a6)
}

func syscall_syscall6X(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	return syscall_syscall6(fn, a1, a2, a3, a4, a5, a6)
}

func syscall_rawSyscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	return syscall_syscall(fn, a1, a2, a3)
}

func syscall_rawSyscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) {
	return syscall_syscall6(fn, a1, a2, a3, a4, a5, a6)
}
`

// The processor features are not used: those are for assembly.
const xsysCPUArm64Shim = `package cpu

func getisar0() uint64 { return 0 }
func getisar1() uint64 { return 0 }
func getpfr0() uint64  { return 0 }
func getzfr0() uint64  { return 0 }
`

func init() {
	if runtime.GOOS == "darwin" {
		goparser.RegisterSourceOverlay("golang.org/x/sys/unix", "mvm_darwin_shim.go", xsysUnixDarwinShim)
	}
	if runtime.GOARCH == "arm64" {
		goparser.RegisterSourceOverlay("golang.org/x/sys/cpu", "mvm_arm64_shim.go", xsysCPUArm64Shim)
	}
	goparser.RegisterSourceOverlay("golang.org/x/sys/unix", "mvm_syscall_shim.go", xsysUnixSyscallShim)
}
