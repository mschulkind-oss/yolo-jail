//go:build !linux && !darwin

package stores

// DeviceIDOf has no device number to report on this platform. 0 is the honest "unattributed":
// PlanHeadroomWarning never guesses a store onto a filesystem from a 0 device.
func DeviceIDOf(path string) uint64 { return 0 }
