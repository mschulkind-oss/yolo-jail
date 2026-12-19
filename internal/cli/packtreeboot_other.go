//go:build !linux && !darwin

package cli

// packTreeBootID is "" on a host with no boot identity source: each reader then keeps its timestamp
// check (BG-D13's fallback).
var packTreeBootID = func() string { return "" }
