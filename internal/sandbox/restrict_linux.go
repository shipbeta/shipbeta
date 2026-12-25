package sandbox

import (
	"os"
	"syscall"
)

// restrict adds limits the kernel enforces, in case one huge allocation gets
// past our own check. If the machine runs low, this process goes first.
func restrict() {
	os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
	const space = 4 << 30 // Go reserves more address space than it uses
	if !raceDetector {    // which reserves far more than this for itself
		syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: space, Max: space})
	}
	syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})
	syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{}) // it never writes files
}
