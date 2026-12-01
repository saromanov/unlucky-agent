//go:build !linux

package baseline

func Detect(string) (Kind, error) {
	return "", unsupported("filesystem snapshots are supported on linux only")
}

func Prepare(Kind, string) (*Layout, error) {
	return nil, unsupported("filesystem snapshots are supported on linux only")
}

func Checkpoint(*Layout, int) error {
	return unsupported("filesystem snapshots are supported on linux only")
}

func Restore(*Layout, string, string, int) error {
	return unsupported("filesystem snapshots are supported on linux only")
}

func Cleanup(*Layout) {}
