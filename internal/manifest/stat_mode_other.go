//go:build !linux

package manifest

func statMode(mode uint16) uint32 { return uint32(mode) }
