//go:build !unix

package cli

func processUsage() *profileUsage { return nil }

func processLimits() map[string]string { return nil }
