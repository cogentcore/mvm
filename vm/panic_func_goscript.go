//go:build goscript

package vm

// countRuns is whether [Machine.Run] counts the runs for [inRun]: the
// JavaScript stack only has the innermost calls, and there is one thread.
const countRuns = true

// inRun returns whether interpreted code is running, which could have called
// the native code that called an interpreted function.
func inRun() bool { return runDepth.Load() > 0 }
