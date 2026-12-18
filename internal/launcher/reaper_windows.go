//go:build !unix

package launcher

// parentDeathReaper is a no-op on Windows because ChildGuard attaches every managed
// llama-server to a JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE Job Object.
type parentDeathReaper struct{}

func (r *parentDeathReaper) Disarm() {}

func spawnParentDeathReaper(_ string, _ int) (*parentDeathReaper, error) {
	return nil, nil
}

// RunChildPGIDReaper is unused on Windows.
func RunChildPGIDReaper(_ int) int {
	return 0
}
