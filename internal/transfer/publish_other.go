//go:build !windows && !linux && !darwin

package transfer

import "os"

func publishNoReplace(source, target string) error { return os.Link(source, target) }
