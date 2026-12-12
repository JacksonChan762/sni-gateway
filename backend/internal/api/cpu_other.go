//go:build !linux && !darwin && !freebsd

package api

func processCPU() (float64, bool) { return 0, false }
