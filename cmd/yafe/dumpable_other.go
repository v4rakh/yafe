//go:build !linux

package main

// disableDumpable does nothing outside Linux.
func disableDumpable() error {
	return nil
}
