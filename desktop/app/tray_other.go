//go:build !windows

package main

func startTray(*App) {}
func stopTray()      {}
