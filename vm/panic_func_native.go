//go:build !goscript

package vm

import (
	"runtime"
	"strings"
)

// countRuns is whether [Machine.Run] counts the runs for [inRun].
const countRuns = false

// inRun returns whether interpreted code is running on this goroutine, which
// called the native code that called an interpreted function. It is only
// used for the error of a function, as it looks at the whole stack.
func inRun() bool {
	pcs := make([]uintptr, 256)
	for skip := 2; ; skip += len(pcs) {
		n := runtime.Callers(skip, pcs)
		if n == 0 {
			return false
		}
		frames := runtime.CallersFrames(pcs[:n])
		for {
			f, more := frames.Next()
			if strings.HasSuffix(f.Function, "/vm.(*Machine).runLoop") {
				return true
			}
			if !more {
				break
			}
		}
		if n < len(pcs) {
			return false
		}
	}
}
